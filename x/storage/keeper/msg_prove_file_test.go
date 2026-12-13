package keeper_test

import (
	"encoding/hex"
	"math/big"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/golang/mock/gomock"

	"github.com/atlas-depin/atlas/x/storage/types"
)

func (suite *KeeperTestSuite) TestProveFile_ClaimsEachMissingReplicaOnce() {
	msgServer, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	first, second, replacement := suite.CreateTestAddress(1), suite.CreateTestAddress(2), suite.CreateTestAddress(3)
	suite.createTestProvider(first, 1000)
	suite.createTestProvider(second, 1000)
	suite.createTestProvider(replacement, 1000)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	root, proof := buildProof(testChunks(), 0)
	file := types.File{Fid: "claim-slots", Creator: owner, Subscription: subID,
		Merkle: hex.EncodeToString(root), Status: "STAGED", Start: now - 100,
		FileSize: 100, Replicas: 2, MissingSince: []int64{now - 50, now - 50}}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.LastRewardsTime.Set(ctx, now-20))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(1_000_000)))
	gomock.InOrder(
		suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").Return(sdk.NewInt64Coin("uatl", 1_000_000)),
		suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName, types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 5_000))).Return(nil),
		suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").Return(sdk.NewInt64Coin("uatl", 995_000)),
		suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName, types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 6_000))).Return(nil),
		suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").Return(sdk.NewInt64Coin("uatl", 989_000)),
		suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName, types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 3_000))).Return(nil),
	)
	msg := &types.MsgProveFile{Creator: first, Fid: file.Fid, Data: proof.Data, Hashes: proof.Hashes, Chunk: proof.Index, Path: proof.Path}
	_, err = msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err)
	stored, err := suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.Equal("STRAY", stored.Status)
	suite.Equal([]int64{now - 50}, stored.MissingSince)
	msg.Creator = second
	ctx = ctx.WithBlockTime(ctx.BlockTime().Add(10 * time.Second))
	_, err = msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err)
	stored, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.Equal("ACTIVE", stored.Status)
	suite.Equal([]string{first, second}, stored.Providers)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.Equal(math.NewInt(989_000), pool)

	ctx = ctx.WithBlockHeight(300)
	suite.Require().NoError(suite.keeper.DestabilizeProvider(ctx, first, stored))
	suite.Require().NoError(suite.keeper.SetChallenge(ctx, types.StorageChallenge{
		ChallengeId: "missed", FileId: file.Fid, Provider: first, DeadlineHeight: 200,
	}))
	suite.keeper.HandleMissedChallenges(ctx)
	stored, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.Equal("STRAY", stored.Status)
	suite.Equal([]int64{now + 10}, stored.MissingSince)

	ctx = ctx.WithBlockTime(ctx.BlockTime().Add(30 * time.Second))
	msg.Creator = replacement
	_, err = msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err)
	stored, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.Equal("ACTIVE", stored.Status)
	suite.Equal([]string{second, replacement}, stored.Providers)
	suite.Empty(stored.MissingSince)
	pool, err = suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.Equal(math.NewInt(986_000), pool)
}

func (suite *KeeperTestSuite) TestProveFile_InvalidClaimDoesNotConsumeVacancy() {
	msgServer, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner, provider := suite.CreateTestAddress(0), suite.CreateTestAddress(1)
	suite.createTestProvider(provider, 1000)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	root, proof := buildProof(testChunks(), 0)
	file := types.File{Fid: "invalid-claim", Creator: owner, Subscription: subID,
		Merkle: hex.EncodeToString(root), Status: "STRAY", Start: now - 100,
		FileSize: 100, Replicas: 1, MissingSince: []int64{now - 10}}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.LastRewardsTime.Set(ctx, now-20))
	_, err = msgServer.ProveFile(ctx, &types.MsgProveFile{
		Creator: provider, Fid: file.Fid, Data: []byte("wrong"), Hashes: proof.Hashes,
		Chunk: proof.Index, Path: proof.Path,
	})
	suite.Require().ErrorIs(err, types.ErrProofInvalid)
	stored, err := suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.Equal(file.MissingSince, stored.MissingSince)
	suite.Empty(stored.Providers)
}

func (suite *KeeperTestSuite) TestProveFile_InvalidCreator() {
	msgServer, ctx := suite.setupMsgServer()

	msg := &types.MsgProveFile{
		Creator: "invalid_bech32",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "invalid address")
}

func (suite *KeeperTestSuite) TestProveFile_InvalidProvider() {
	msgServer, ctx := suite.setupMsgServer()

	// Creator is valid but not registered as a provider
	creator := suite.CreateTestAddress(0)

	msg := &types.MsgProveFile{
		Creator: creator,
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "invalid provider address")
}

func (suite *KeeperTestSuite) TestProveFile_StrayClaim_FileNotFound() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	suite.createTestProvider(creator, 1_000_000_000_000)

	msg := &types.MsgProveFile{
		Creator: creator,
		Fid:     "nonexistent-file",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "file not found")
}

func (suite *KeeperTestSuite) TestProveFile_StrayClaim_FileAlreadyActive() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	suite.createTestProvider(provider, 1_000_000_000_000)

	// Create a subscription and a file with ACTIVE status (already has all providers)
	end := ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewIntFromBigInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)),
	}
	subId, _ := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)

	file := suite.createTestFileWithSub("active-file", creator, subId, 1024*1024, 1, []string{provider})
	file.Status = "ACTIVE"
	suite.Require().NoError(suite.keeper.SetFile(suite.ctx, file))

	msg := &types.MsgProveFile{
		Creator: provider,
		Fid:     "active-file",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "not a stray")
}

func (suite *KeeperTestSuite) TestProveFile_StrayClaim_ProviderAlreadyAssigned() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	suite.createTestProvider(provider, 1_000_000_000_000)
	end := ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewIntFromBigInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)),
	}
	subId, _ := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)

	// File already has this provider — create as STRAY so the "already assigned" check fires
	// (not enough replicas met, so status won't be ACTIVE)
	file := suite.createTestFileWithSub("dup-file", creator, subId, 1024*1024, 3, []string{provider})
	file.Status = "STRAY"
	suite.Require().NoError(suite.keeper.SetFile(suite.ctx, file))

	msg := &types.MsgProveFile{
		Creator: provider,
		Fid:     "dup-file",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "already assigned")
}

func (suite *KeeperTestSuite) TestProveFile_StrayClaim_SubscriptionExpired() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	suite.createTestProvider(provider, 1_000_000_000_000)
	// Expired subscription
	end := ctx.BlockTime().Add(-1 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime().Add(-24 * time.Hour),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewIntFromBigInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)),
	}
	subId, _ := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)

	file := suite.createTestFileWithSub("expired-claim-file", creator, subId, 1024*1024, 3, []string{})
	file.Start = end.Unix()
	suite.Require().NoError(suite.keeper.SetFile(ctx, file))

	msg := &types.MsgProveFile{
		Creator: provider,
		Fid:     "expired-claim-file",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err, "expired sub should silently handle expiry")
}

func (suite *KeeperTestSuite) TestProveFile_Challenge_ExpiredSubscription() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	suite.createTestProvider(provider, 1_000_000_000_000)

	// Expired sub
	end := ctx.BlockTime().Add(-1 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime().Add(-24 * time.Hour),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewIntFromBigInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)),
	}
	subId, _ := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)

	file := suite.createTestFileWithSub("challenge-expired-file", creator, subId, 1024*1024, 3, []string{provider})
	file.Start = end.Unix()
	suite.Require().NoError(suite.keeper.SetFile(ctx, file))

	// Create a challenge
	challenge := types.StorageChallenge{
		ChallengeId:    "test-challenge-expired",
		FileId:         file.Fid,
		FileMerkle:     file.Merkle,
		Provider:       provider,
		ChunkIndex:     0,
		CreatedHeight:  100,
		DeadlineHeight: 200,
	}
	suite.Require().NoError(suite.keeper.SetChallenge(suite.ctx, challenge))

	msg := &types.MsgProveFile{
		Creator:     provider,
		Fid:         file.Fid,
		ChallengeId: "test-challenge-expired",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err, "expired sub should handle and return success")

	// Challenge should be removed
	_, err = suite.keeper.GetChallenge(suite.ctx, provider, "test-challenge-expired")
	suite.Require().Error(err)
}

func (suite *KeeperTestSuite) TestProveFile_Challenge_NotFound() {
	msgServer, ctx := suite.setupMsgServer()

	provider := suite.CreateTestAddress(0)
	suite.createTestProvider(provider, 1_000_000_000_000)

	msg := &types.MsgProveFile{
		Creator:     provider,
		Fid:         "some-file",
		ChallengeId: "nonexistent-challenge",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().NoError(err, "missing challenge is handled silently")
}

func (suite *KeeperTestSuite) TestProveFile_Challenge_BadProvider() {
	msgServer, ctx := suite.setupMsgServer()

	owner := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)
	attacker := suite.CreateTestAddress(2)

	suite.createTestProvider(attacker, 1_000_000_000_000)

	end := ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewIntFromBigInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)),
	}
	subId, _ := suite.keeper.SetNewStorageSubscription(suite.ctx, owner, sub)

	file := suite.createTestFileWithSub("bad-prov-file", owner, subId, 1024*1024, 3, []string{provider})

	// Challenge for a DIFFERENT provider than the file's actual provider
	challenge := types.StorageChallenge{
		ChallengeId:    "bad-prov-challenge",
		FileId:         file.Fid,
		FileMerkle:     file.Merkle,
		Provider:       attacker,
		ChunkIndex:     0,
		CreatedHeight:  100,
		DeadlineHeight: 200,
	}
	suite.Require().NoError(suite.keeper.SetChallenge(suite.ctx, challenge))

	msg := &types.MsgProveFile{
		Creator:     attacker,
		Fid:         file.Fid,
		ChallengeId: "bad-prov-challenge",
	}
	_, err := msgServer.ProveFile(ctx, msg)
	suite.Require().Error(err)
}

// TestProveFile_StrayClaim_Success and TestProveFile_Challenge_Success require
// constructing a valid Merkle proof via the tree builder. Those tests need a
// helper that creates a file with a known Merkle root and generates valid
// proof data (Data, Hashes, Path, Chunk) for a leaf in that tree.
