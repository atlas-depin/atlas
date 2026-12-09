package app

import (
	"testing"
	"time"

	"cosmossdk.io/collections"
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/stretchr/testify/require"

	"github.com/atlas-depin/atlas/x/storage/types"
)

func TestStrayRewardsUpgradeRegistered(t *testing.T) {
	opts := make(simtestutil.AppOptionsMap)
	opts[flags.FlagHome] = t.TempDir()
	app := New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, opts, baseapp.SetChainID("atlas-test"))
	require.True(t, app.UpgradeKeeper.HasHandler(StrayRewardsUpgrade))
	when := time.Unix(1_800_000_000, 0).UTC()
	ctx := app.NewUncachedContext(false, cmtproto.Header{Height: 100, Time: when})
	require.NoError(t, app.UpgradeKeeper.SetModuleVersionMap(ctx, app.ModuleManager.GetVersionMap()))
	require.NoError(t, app.StorageKeeper.LastRewardsTime.Set(ctx, when.Unix()-10))
	require.NoError(t, app.StorageKeeper.SetProvider(ctx, types.Provider{Address: "provider", SpaceUsed: 100}))
	require.NoError(t, app.StorageKeeper.SetStorageSubscription(ctx, "owner", types.StorageSubscription{
		Id: "sub", End: when.Add(time.Hour), Credits: math.ZeroInt(),
	}))
	file := types.File{Fid: "upgrade-test", Creator: "owner", Subscription: "sub", Status: "STRAY", FileSize: 25, Replicas: 3, Providers: []string{"provider"}}
	require.NoError(t, app.StorageKeeper.SetNewFile(ctx, file))
	require.NoError(t, app.StorageKeeper.SubscriptionProviderBytes.Set(ctx, collections.Join("sub", "provider"), 900))
	require.NoError(t, app.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: StrayRewardsUpgrade, Height: 100}))
	stored, err := app.StorageKeeper.GetFile(ctx, file.Fid)
	require.NoError(t, err)
	require.Empty(t, stored.MissingSince)
	provider, err := app.StorageKeeper.GetProvider(ctx, "provider")
	require.NoError(t, err)
	require.Equal(t, int64(25), provider.SpaceUsed)
	require.Equal(t, int64(750), provider.CreditDelta)
	tracked, err := app.StorageKeeper.SubscriptionProviderBytes.Get(ctx, collections.Join("sub", "provider"))
	require.NoError(t, err)
	require.Equal(t, int64(25), tracked)
}
