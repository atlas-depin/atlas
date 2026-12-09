package upgrades

import (
	"errors"
	"fmt"
	"sort"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atlas-depin/atlas/x/storage/keeper"
	"github.com/atlas-depin/atlas/x/storage/types"
)

// ReconcileProviderSpace rebuilds registered providers' usage from live files.
func ReconcileProviderSpace(k keeper.Keeper, ctx sdk.Context) error {
	// Expire subscriptions first so the end blocker cannot subtract their
	// tracked bytes again after the corrected totals are written.
	if err := k.ExpireSubscriptions(ctx); err != nil {
		return err
	}

	providers, err := k.GetAllProviders(ctx)
	if err != nil {
		return err
	}
	used := make(map[string]int64, len(providers))
	type subscriptionProvider struct {
		subscription string
		provider     string
	}
	bySubscription := make(map[subscriptionProvider]int64)
	for _, provider := range providers {
		used[provider.Address] = 0
	}

	iter, err := k.FileStore.Iterate(ctx, nil)
	if err != nil {
		return err
	}
	for ; iter.Valid(); iter.Next() {
		file, err := iter.Value()
		if err != nil {
			iter.Close()
			return err
		}
		if file.Status != "ACTIVE" && file.Status != "STRAY" {
			continue
		}
		sub, err := k.GetStorageSubscription(ctx, file.Creator, file.Subscription)
		if errors.Is(err, types.ErrSubscriptionNotFound) {
			continue
		}
		if err != nil {
			iter.Close()
			return err
		}
		if !sub.End.After(ctx.BlockTime()) {
			continue
		}
		if file.FileSize < 0 {
			iter.Close()
			return fmt.Errorf("negative file size for %s", file.Fid)
		}
		seen := make(map[string]bool, len(file.Providers))
		for _, address := range file.Providers {
			if seen[address] {
				iter.Close()
				return fmt.Errorf("duplicate provider %s for file %s", address, file.Fid)
			}
			seen[address] = true
			current, registered := used[address]
			if !registered {
				continue
			}
			total := math.NewInt(current).AddRaw(file.FileSize)
			if !total.IsInt64() {
				iter.Close()
				return fmt.Errorf("space used exceeds int64 for provider %s", address)
			}
			used[address] = total.Int64()
			key := subscriptionProvider{subscription: sub.Id, provider: address}
			subTotal := math.NewInt(bySubscription[key]).AddRaw(file.FileSize)
			if !subTotal.IsInt64() {
				iter.Close()
				return fmt.Errorf("subscription %s space used exceeds int64 for provider %s", sub.Id, address)
			}
			bySubscription[key] = subTotal.Int64()
		}
	}
	if err := iter.Close(); err != nil {
		return err
	}

	lastReward, err := k.LastRewardsTime.Get(ctx)
	if err != nil {
		return err
	}
	elapsed := int64(0)
	if lastReward != 0 {
		elapsed = max(int64(0), ctx.BlockTime().Unix()-lastReward)
	}
	// GetAllProviders returns store order; keep writes deterministic.
	for _, provider := range providers {
		corrected := used[provider.Address]
		adjustment := math.NewInt(provider.SpaceUsed).Sub(math.NewInt(corrected)).MulRaw(elapsed)
		delta := math.NewInt(provider.CreditDelta).Add(adjustment)
		if !delta.IsInt64() {
			return fmt.Errorf("credit delta exceeds int64 for provider %s", provider.Address)
		}
		provider.CreditDelta = delta.Int64()
		provider.SpaceUsed = corrected
	}

	// Remove old entries in bounded batches, after closing each iterator.
	const batchSize = 500
	var cursor collections.Pair[string, string]
	var hasCursor bool
	for {
		rng := &collections.Range[collections.Pair[string, string]]{}
		if hasCursor {
			rng.StartExclusive(cursor)
		}
		iter, err := k.SubscriptionProviderBytes.Iterate(ctx, rng)
		if err != nil {
			return err
		}
		var keys []collections.Pair[string, string]
		for ; iter.Valid() && len(keys) < batchSize; iter.Next() {
			key, err := iter.Key()
			if err != nil {
				iter.Close()
				return err
			}
			keys = append(keys, key)
		}
		if err := iter.Close(); err != nil {
			return err
		}
		if len(keys) == 0 {
			break
		}
		for _, key := range keys {
			if err := k.SubscriptionProviderBytes.Remove(ctx, key); err != nil {
				return err
			}
		}
		cursor, hasCursor = keys[len(keys)-1], true
	}

	keys := make([]subscriptionProvider, 0, len(bySubscription))
	for key, bytes := range bySubscription {
		if bytes > 0 {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].subscription != keys[j].subscription {
			return keys[i].subscription < keys[j].subscription
		}
		return keys[i].provider < keys[j].provider
	})
	for _, key := range keys {
		if err := k.SubscriptionProviderBytes.Set(ctx, collections.Join(key.subscription, key.provider), bySubscription[key]); err != nil {
			return err
		}
	}
	for _, provider := range providers {
		if err := k.SetProvider(ctx, *provider); err != nil {
			return err
		}
	}
	return nil
}
