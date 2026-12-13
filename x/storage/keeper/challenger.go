package keeper

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/atlas-depin/atlas/x/storage/types"

	"cosmossdk.io/collections"
	"github.com/cespare/xxhash"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

/*
Initiates a challenge window by taking a snapshot of the total file count and resetting the iteration cursor.
*/
func (k Keeper) StartChallengeWindow(ctx sdk.Context) {
	params, _ := k.Params.Get(ctx)
	windowIndex := ctx.BlockHeight() / int64(params.ProofWindowBlocks)

	currentFileCount, _ := k.FileCount.Get(ctx)
	_ = k.ChallengeFilesCount.Set(ctx, currentFileCount)
	_ = k.ChallengeFilesCursor.Set(ctx, []byte{})

	ctx.Logger().Info("Challenge window started", "height", ctx.BlockHeight(), "snapshot_eligible", currentFileCount)
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeNewChallengeWindow,
			sdk.NewAttribute("module", types.ModuleName),
			sdk.NewAttribute("window", strconv.FormatInt(windowIndex, 10)),
		),
	)
}

/*
Initiates a challenge round.
Computes the # of files to challenge this round, iterates through # more files and generates challenges for each file+provider.
*/
func (k Keeper) StartChallengeRound(ctx sdk.Context, roundIdx uint64) {
	params, _ := k.Params.Get(ctx)
	fileCount, _ := k.ChallengeFilesCount.Get(ctx)

	windowIndex := uint64(ctx.BlockHeight() / int64(params.ProofWindowBlocks))
	isAscending := windowIndex%2 == 0

	numThisRound := k.computeProofsThisRound(ctx, fileCount, roundIdx)

	// compute iteration cursor
	cursorBz, _ := k.ChallengeFilesCursor.Get(ctx)
	var resume bool
	var cursor collections.Triple[string, string, string]
	if len(cursorBz) > 0 {
		_, decoded, err := k.FileStore.KeyCodec().Decode(cursorBz)
		if err == nil {
			cursor = decoded
			resume = true
		} else {
			ctx.Logger().Error("Null challenge cursor decode, starting from beginning", "err", err)
		}
	} else if roundIdx > 0 {
		ctx.Logger().Warn("No more files remainin for proof round")
		return
	}

	// set iteration cursor & direction
	crange := &collections.Range[collections.Triple[string, string, string]]{}
	if isAscending {
		if resume {
			crange.StartInclusive(cursor)
		}
	} else {
		if resume {
			crange.EndInclusive(cursor)
		}
		crange.Descending()
	}

	// iterate
	var counter uint64
	var lastKeyBz []byte = cursorBz
	iter, err := k.FileStore.Iterate(ctx, crange)
	if err != nil {
		ctx.Logger().Error("Failed to iterate FileStore", "err", err, "ascending", isAscending)
		return
	}
	defer iter.Close()
	if iter.Valid() && resume {
		iter.Next()
	}

	for iter.Valid() && counter < numThisRound {
		triple, keyErr := iter.Key()
		if keyErr != nil {
			ctx.Logger().Error("Challenge file key decode fail", "err", keyErr)
			iter.Next()
			continue
		}

		file, valErr := iter.Value()
		if valErr != nil {
			ctx.Logger().Error("Challenge file value decode fail", "err", valErr)
			iter.Next()
			continue
		}

		if file.Status == "STAGED" || file.Status == "DEAD" {
			iter.Next()
			continue
		}

		k.IssueChallengeForFile(ctx, file, roundIdx, params.ProofRoundBlocks)
		counter++
		if counter == numThisRound {
			size := k.FileStore.KeyCodec().Size(triple)
			keyBz := make([]byte, size)
			written, encErr := k.FileStore.KeyCodec().Encode(keyBz, triple)
			if encErr != nil {
				ctx.Logger().Error("Challenge cursor encode failed", "err", encErr)
				iter.Next()
				continue
			}
			lastKeyBz = keyBz[:written] // safe slice
		}

		iter.Next()
	}

	// update cursor to last successfully processed key
	if setErr := k.ChallengeFilesCursor.Set(ctx, lastKeyBz); setErr != nil {
		ctx.Logger().Error("Failed to set challenge cursor", "err", setErr)
	}

	// Emit event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeNewChallengeRound,
			sdk.NewAttribute("module", types.ModuleName),
			sdk.NewAttribute("round", strconv.FormatUint(roundIdx, 10)),
			sdk.NewAttribute("window", strconv.FormatUint(windowIndex, 10)),
			sdk.NewAttribute("challenged_count", strconv.FormatUint(counter, 10)),
		),
	)
}

/*
Generate and issue proof challenges for a file.
*/
func (k Keeper) IssueChallengeForFile(ctx sdk.Context, file types.File, round uint64, blocks uint64) ([]types.StorageChallenge, error) {
	// Validate file has providers
	if len(file.Providers) == 0 {
		return nil, fmt.Errorf("file has no providers: %s", file.Fid)
	}
	// Validate file size
	if file.FileSize == 0 {
		return nil, fmt.Errorf("file has zero size: %s", file.Fid)
	}
	// Compute total chunks
	chunkCount := types.ComputeChunkCount(file.FileSize)
	if chunkCount == 0 {
		return nil, fmt.Errorf("invalid chunk count for file size %d", file.FileSize)
	}

	// Get deterministic seed source: previous block hash
	prevHash := ctx.BlockHeader().LastBlockId.Hash
	height := uint64(ctx.BlockHeight())

	// Pre-allocate global seed base (deterministic per file + round)
	globalSeed := make([]byte, 0, len(prevHash)+len(file.Fid)+8)
	globalSeed = append(globalSeed, prevHash...)
	globalSeed = append(globalSeed, []byte(file.Fid)...)
	globalSeed = binary.BigEndian.AppendUint64(globalSeed, round)

	for i, providerAddr := range file.Providers {
		// Provider-specific seed: globalSeed + position (assuming <256 providers)
		seed := append(globalSeed, byte(i))
		chunkIndex := xxhash.Sum64(seed) % chunkCount

		challengeID := types.GenerateChallengeID(height, file.Fid, providerAddr)
		challenge := types.StorageChallenge{
			ChallengeId:    challengeID,
			FileId:         file.Fid,
			FileMerkle:     file.Merkle,
			Provider:       providerAddr,
			ChunkIndex:     chunkIndex,
			CreatedHeight:  height,
			DeadlineHeight: height + blocks,
		}

		if err := k.SetChallenge(ctx, challenge); err != nil {
			ctx.Logger().Error("failed to store challenge", "err", err, "fid", file.Fid, "provider", providerAddr)
			continue
		}
	}

	return nil, nil
}

/*
HandleMissedChallenges scans all active challenges and handles timeouts
*/
func (k Keeper) HandleMissedChallenges(ctx sdk.Context) {
	currentHeight := uint64(ctx.BlockHeight()) + 1

	// Iterate over ALL challenges (assuming you have a prefix map for them)
	iter, err := k.ChallengeStore.Iterate(ctx, nil) // full range; adjust if you have a different prefix
	if err != nil {
		ctx.Logger().Error("Failed to iterate challenges for missed detection", "err", err)
		return
	}
	defer iter.Close()

	var missedCount uint64
	for iter.Valid() {
		challenge, err := iter.Value()
		if err != nil {
			ctx.Logger().Error("Failed to decode challenge", "err", err)
			iter.Next()
			continue
		}

		// Check deadline
		if currentHeight >= uint64(challenge.DeadlineHeight) {

			// Missed proof - apply penalty
			if k.handleMissedChallenge(ctx, challenge) {
				missedCount++
				ctx.Logger().Warn("Detected and penalized missed challenge",
					"challenge_id", challenge.ChallengeId,
					"provider", challenge.Provider,
					"file_id", challenge.FileId,
					"deadline", challenge.DeadlineHeight,
					"current_height", currentHeight,
				)
			}

			// Remove it
			if err := k.RemoveChallenge(ctx, challenge.Provider, challenge.ChallengeId); err != nil {
				ctx.Logger().Error("Failed to remove missed challenge", "id", challenge.ChallengeId, "err", err)
			}
		}

		iter.Next()
	}

	if missedCount > 0 {
		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeMissedProofsDetected,
				sdk.NewAttribute("missed_count", strconv.FormatUint(missedCount, 10)),
				sdk.NewAttribute("height", strconv.FormatUint(currentHeight, 10)),
			),
		)
	}
}

/*
Slash provider rewards and remove the provider from the file.
*/
func (k Keeper) handleMissedChallenge(ctx sdk.Context, challenge types.StorageChallenge) bool {
	file, err := k.GetFile(ctx, challenge.FileId)
	if err != nil {
		return false
	}
	sub, err := k.GetStorageSubscription(ctx, file.Creator, file.Subscription)
	if err != nil && !errors.Is(err, types.ErrSubscriptionNotFound) {
		ctx.Logger().Error("Failed to get subscription for missed challenge", "err", err)
		return false
	}
	if err != nil || !sub.End.After(ctx.BlockTime()) {
		if err := k.ExpireFile(ctx, file, &sub); err != nil {
			ctx.Logger().Error("Failed to expire file for missed challenge", "err", err)
		}
		return false
	}

	t_0, err := k.LastRewardsTime.Get(ctx)
	if err != nil {
		return false
	}
	elapsed := min(int64(0), t_0-ctx.BlockTime().Unix())

	for i, v := range file.Providers {
		if v == challenge.Provider {
			provider, providerErr := k.GetProvider(ctx, challenge.Provider)
			if providerErr == nil {
				provider.CreditDelta += file.FileSize * elapsed * 2
				if err := k.SetProvider(ctx, provider); err != nil {
					ctx.Logger().Error("Failed to apply missed proof penalty", "err", err)
					return false
				}
			}
			if slices.Contains(file.UnstableProviders, challenge.Provider) {
				if providerErr == nil {
					if err := k.DecrementProviderSpaceUsed(ctx, challenge.Provider, file.FileSize, -elapsed); err != nil {
						ctx.Logger().Error("Failed to remove provider capacity", "err", err)
						return false
					}
				}
				file.Providers = append(file.Providers[:i], file.Providers[i+1:]...)
				file.MissingSince = append(file.MissingSince, ctx.BlockTime().Unix())

				// Remove this provider's bytes from the per-subscription tracker.
				subProvKey := collections.Join(file.Subscription, challenge.Provider)
				currentBytes, getErr := k.SubscriptionProviderBytes.Get(ctx, subProvKey)
				if getErr == nil {
					newBytes := currentBytes - file.FileSize
					if newBytes <= 0 {
						_ = k.SubscriptionProviderBytes.Remove(ctx, subProvKey)
					} else {
						_ = k.SubscriptionProviderBytes.Set(ctx, subProvKey, newBytes)
					}
				}

				if len(file.Providers) == 0 {
					file.Status = "DEAD"
					k.DecrementFileCount(ctx)
				} else if len(file.Providers) < int(file.Replicas) {
					file.Status = "STRAY"
				}
				k.StabilizeProvider(ctx, challenge.Provider, file)
			} else {
				k.DestabilizeProvider(ctx, challenge.Provider, file)
			}
			break
		}
	}
	return true
}

func (k Keeper) computeProofsThisRound(ctx sdk.Context, N uint64, roundIdx uint64) uint64 {
	params, _ := k.Params.Get(ctx)
	R := params.ProofRoundBlocks
	W := params.ProofWindowBlocks

	term1 := (N*R*(roundIdx+1) + W - 1) / W
	term2 := (N*R*roundIdx + W - 1) / W

	return term1 - term2
}
