package upgrades_test

import (
	"fmt"
	"testing"
	"time"

	"cosmossdk.io/collections"
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/stretchr/testify/require"

	"github.com/atlas-depin/atlas/app"
	"github.com/atlas-depin/atlas/app/upgrades"
	"github.com/atlas-depin/atlas/x/storage/types"
)

func TestReconcileProviderSpace(t *testing.T) {
	opts := make(simtestutil.AppOptionsMap)
	opts[flags.FlagHome] = t.TempDir()
	chain := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, opts, baseapp.SetChainID("atlas-test"))
	ctx := chain.NewUncachedContext(false, cmtproto.Header{Height: 100, Time: time.Unix(1_800_000_000, 0).UTC()})
	k := chain.StorageKeeper
	require.NoError(t, k.InitGenesis(ctx, *types.DefaultGenesis()))
	owner, a, b, c := "owner", "provider-a", "provider-b", "provider-c"
	for _, provider := range []types.Provider{
		{Address: a, SpaceUsed: 150, SpaceAvailable: 1000, CreditDelta: 7},
		{Address: b, SpaceUsed: 200, SpaceAvailable: 1000, CreditDelta: 5},
		{Address: c, SpaceUsed: 20, SpaceAvailable: 1000},
	} {
		require.NoError(t, k.SetProvider(ctx, provider))
	}
	now := ctx.BlockTime().Unix()
	require.NoError(t, k.LastRewardsTime.Set(ctx, now-10))
	liveID, err := k.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), Credits: math.ZeroInt(),
	})
	require.NoError(t, err)
	expiredID, err := k.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(-5 * time.Second), Credits: math.ZeroInt(),
	})
	require.NoError(t, err)
	require.NoError(t, k.SubscriptionProviderBytes.Set(ctx, collections.Join(expiredID, a), 30))
	require.NoError(t, k.SubscriptionProviderBytes.Set(ctx, collections.Join(liveID, a), 999))
	require.NoError(t, k.SubscriptionProviderBytes.Set(ctx, collections.Join(liveID, "unregistered"), 40))
	for i := 0; i < 501; i++ {
		require.NoError(t, k.SubscriptionProviderBytes.Set(ctx, collections.Join(fmt.Sprintf("stale-%03d", i), a), 1))
	}
	for _, file := range []types.File{
		{Fid: "active", Creator: owner, Subscription: liveID, Status: "ACTIVE", FileSize: 100, Providers: []string{a, b}},
		{Fid: "stray", Creator: owner, Subscription: liveID, Status: "STRAY", FileSize: 40, Providers: []string{a, "unregistered"}, UnstableProviders: []string{a}},
		{Fid: "expired", Creator: owner, Subscription: expiredID, Status: "STRAY", FileSize: 30, Providers: []string{a}},
		{Fid: "missing-sub", Creator: owner, Subscription: "gone", Status: "ACTIVE", FileSize: 500, Providers: []string{a}},
		{Fid: "staged", Creator: owner, Subscription: liveID, Status: "STAGED", FileSize: 300, Providers: []string{a}},
		{Fid: "dead", Creator: owner, Subscription: liveID, Status: "DEAD", FileSize: 300, Providers: []string{a}},
	} {
		require.NoError(t, k.SetNewFile(ctx, file))
	}
	require.NoError(t, upgrades.ReconcileProviderSpace(k, ctx))
	for _, expected := range []struct {
		address string
		bytes   int64
	}{{a, 140}, {b, 100}} {
		bytes, err := k.SubscriptionProviderBytes.Get(ctx, collections.Join(liveID, expected.address))
		require.NoError(t, err)
		require.Equal(t, expected.bytes, bytes)
	}
	for _, key := range []collections.Pair[string, string]{
		collections.Join(expiredID, a), collections.Join(liveID, "unregistered"),
		collections.Join("stale-000", a), collections.Join("stale-499", a), collections.Join("stale-500", a),
	} {
		has, err := k.SubscriptionProviderBytes.Has(ctx, key)
		require.NoError(t, err)
		require.False(t, has)
	}
	for _, expected := range []struct {
		address string
		used    int64
		delta   int64
	}{{a, 140, -43}, {b, 100, 1005}, {c, 0, 200}} {
		provider, err := k.GetProvider(ctx, expected.address)
		require.NoError(t, err)
		require.Equal(t, expected.used, provider.SpaceUsed)
		require.Equal(t, expected.delta, provider.CreditDelta)
	}
	// Expiry must not subtract the old bytes again in the next end block.
	require.NoError(t, k.ExpireSubscriptions(ctx))
	provider, err := k.GetProvider(ctx, a)
	require.NoError(t, err)
	require.Equal(t, int64(140), provider.SpaceUsed)
	require.NoError(t, upgrades.ReconcileProviderSpace(k, ctx))
	provider, err = k.GetProvider(ctx, a)
	require.NoError(t, err)
	require.Equal(t, int64(140), provider.SpaceUsed)
	require.Equal(t, int64(-43), provider.CreditDelta)

	// The rebuilt live tracker must release exactly the assigned bytes later.
	expiryCtx := ctx.WithBlockTime(ctx.BlockTime().Add(time.Hour + time.Second))
	require.NoError(t, k.ExpireSubscriptions(expiryCtx))
	for _, address := range []string{a, b} {
		provider, err := k.GetProvider(expiryCtx, address)
		require.NoError(t, err)
		require.Zero(t, provider.SpaceUsed)
	}
}
