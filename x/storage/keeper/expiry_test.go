package keeper_test

import (
	"errors"
	"time"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/golang/mock/gomock"

	"github.com/atlas-depin/atlas/x/storage/types"
)

func (suite *KeeperTestSuite) TestExpireFile_Dead_RemovesWithoutDecrement() {
	owner := suite.CreateTestAddress(0)
	file := suite.createTestFile("dead-file", owner, 1024, 1, nil)

	// Simulate the challenger killing the file.
	file.Status = "DEAD"
	suite.Require().NoError(suite.keeper.SetFile(suite.ctx, file))
	suite.Require().NoError(suite.keeper.DecrementFileCount(suite.ctx))

	suite.Require().NoError(suite.keeper.ExpireFile(suite.ctx, file, nil))

	// Dead files were already removed from the file count.
	_, err := suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)

	count, err := suite.keeper.FileCount.Get(suite.ctx)
	suite.Require().NoError(err)
	suite.Require().Equal(uint64(0), count)
}

func (suite *KeeperTestSuite) TestExpireFile_Staged_RemovesWithoutDecrement() {
	owner := suite.CreateTestAddress(0)
	file := types.File{
		Fid:      "staged-expire",
		Creator:  owner,
		Status:   "STAGED",
		FileSize: 1024,
		Replicas: 3,
	}
	suite.Require().NoError(suite.keeper.SetNewFile(suite.ctx, file))

	// Staged files were never counted (count increments on first proof).
	suite.Require().NoError(suite.keeper.ExpireFile(suite.ctx, file, nil))

	_, err := suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)

	count, err := suite.keeper.FileCount.Get(suite.ctx)
	suite.Require().NoError(err)
	suite.Require().Equal(uint64(0), count)
}

func (suite *KeeperTestSuite) TestExpireFile_NoSubscription() {
	owner := suite.CreateTestAddress(0)
	file := suite.createTestFile("no-sub-expire", owner, 1024, 1, nil)

	suite.Require().NoError(suite.keeper.ExpireFile(suite.ctx, file, nil))

	_, err := suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)

	count, err := suite.keeper.FileCount.Get(suite.ctx)
	suite.Require().NoError(err)
	suite.Require().Equal(uint64(0), count)
}

func (suite *KeeperTestSuite) TestExpireFile_Normal() {
	owner := suite.CreateTestAddress(0)
	providerAddr := suite.CreateTestAddress(1)

	end := suite.ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          suite.ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000,
		Credits:        math.NewInt(1_000_000),
	}
	subId, err := suite.keeper.SetNewStorageSubscription(suite.ctx, owner, sub)
	suite.Require().NoError(err)

	// Provider holds the file's 1024 bytes.
	suite.Require().NoError(suite.keeper.SetProvider(suite.ctx, types.Provider{
		Address:   providerAddr,
		Hostname:  "provider-1",
		SpaceUsed: 1024,
	}))

	file := suite.createTestFileWithSub("expire-file", owner, subId, 1024, 3, []string{providerAddr})

	subProvKey := collections.Join(subId, providerAddr)
	suite.Require().NoError(suite.keeper.SubscriptionProviderBytes.Set(suite.ctx, subProvKey, 1024))

	suite.Require().NoError(suite.keeper.ExpireFile(suite.ctx, file, &sub))

	// Provider space freed and credit delta accrued since genesis rewards time (0).
	delta := end.Unix() - 0
	provider, err := suite.keeper.GetProvider(suite.ctx, providerAddr)
	suite.Require().NoError(err)
	suite.Require().Equal(int64(0), provider.SpaceUsed)
	suite.Require().Equal(int64(1024)*delta, provider.CreditDelta)

	// Per-subscription tracker cleaned up.
	_, err = suite.keeper.SubscriptionProviderBytes.Get(suite.ctx, subProvKey)
	suite.Require().Error(err)

	// File record removed and the global count decremented.
	_, err = suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)

	count, err := suite.keeper.FileCount.Get(suite.ctx)
	suite.Require().NoError(err)
	suite.Require().Equal(uint64(0), count)

	// Expiry event emitted.
	events := suite.ctx.EventManager().Events()
	suite.Require().NotEmpty(events)
	suite.Require().Equal(types.EventTypeExpireFile, events[len(events)-1].Type)
}

func (suite *KeeperTestSuite) TestExpireSubscriptions() {
	owner := suite.CreateTestAddress(0)
	providerAddr := suite.CreateTestAddress(1)

	// Expired subscription: End is an hour in the past.
	end := suite.ctx.BlockTime().Add(-1 * time.Hour)
	sub := types.StorageSubscription{
		Start:          suite.ctx.BlockTime().Add(-48 * time.Hour),
		End:            end,
		SpaceAvailable: 1_000_000,
		Credits:        math.NewInt(1_000_000),
	}
	subId, err := suite.keeper.SetNewStorageSubscription(suite.ctx, owner, sub)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.SetDefaultStorageSubscriptionId(suite.ctx, owner, subId))

	// Provider holds 500 bytes under this subscription.
	suite.Require().NoError(suite.keeper.SetProvider(suite.ctx, types.Provider{
		Address:   providerAddr,
		Hostname:  "provider-1",
		SpaceUsed: 500,
	}))

	subProvKey := collections.Join(subId, providerAddr)
	suite.Require().NoError(suite.keeper.SubscriptionProviderBytes.Set(suite.ctx, subProvKey, 500))

	suite.Require().NoError(suite.keeper.ExpireSubscriptions(suite.ctx))

	// Provider space freed via the per-subscription tracker.
	delta := end.Unix() - 0
	provider, err := suite.keeper.GetProvider(suite.ctx, providerAddr)
	suite.Require().NoError(err)
	suite.Require().Equal(int64(0), provider.SpaceUsed)
	suite.Require().Equal(int64(500)*delta, provider.CreditDelta)

	// Tracker entry removed.
	_, err = suite.keeper.SubscriptionProviderBytes.Get(suite.ctx, subProvKey)
	suite.Require().Error(err)

	// Subscription record gone and the default id cleared.
	_, err = suite.keeper.GetStorageSubscription(suite.ctx, owner, subId)
	suite.Require().ErrorIs(err, types.ErrSubscriptionNotFound)
	expiredAt, err := suite.keeper.ExpiredSubscriptionEnds.Get(suite.ctx, subId)
	suite.Require().NoError(err)
	suite.Equal(end.Unix(), expiredAt)

	_, err = suite.keeper.GetDefaultStorageSubscriptionId(suite.ctx, owner)
	suite.Require().Error(err)

	// Expiry index entry cleaned up.
	suite.Require().False(suite.keeper.SubscriptionExpiryIndex.Has(suite.ctx, collections.Join3(end.Unix(), subId, owner)))
}

func (suite *KeeperTestSuite) TestExpireFile_SettlesUntilSubscriptionEnd() {
	ctx := suite.ctx
	now := ctx.BlockTime().Unix()
	owner, provider := suite.CreateTestAddress(0), suite.CreateTestAddress(1)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(-40 * time.Second), SpaceAvailable: 1000, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	file := types.File{Fid: "expired-stray", Creator: owner, Subscription: subID, Status: "STRAY",
		Start: now - 100, FileSize: 100, Replicas: 4, Providers: []string{provider},
		MissingSince: []int64{now - 60, now - 20}}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.IncrementFileCount(ctx))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	suite.Require().NoError(suite.keeper.ExpireSubscriptions(ctx))
	// One vacancy since upload, one for 20 seconds, and one after expiry.
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 200_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 16_000))).Return(nil)
	suite.Require().NoError(suite.keeper.ExpireFile(ctx, file, &types.StorageSubscription{}))
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(92_000)))
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
	end, err := suite.keeper.ExpiredSubscriptionEnds.Get(ctx, subID)
	suite.Require().NoError(err)
	suite.Equal(now-40, end)
}

func (suite *KeeperTestSuite) TestExpireFile_StagedWithLiveExpiryRecord() {
	ctx := suite.ctx
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(-10 * time.Second), SpaceAvailable: 1000, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	file := types.File{Fid: "expired-staged", Creator: owner, Subscription: subID,
		Status: "STAGED", Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 4_000))).Return(nil)
	sub, err := suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.ExpireFile(ctx, file, &sub))
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(96_000)))
	count, err := suite.keeper.FileCount.Get(ctx)
	suite.Require().NoError(err)
	suite.Zero(count)
}

func (suite *KeeperTestSuite) TestExpireFile_POLFailureKeepsFileAndCredits() {
	ctx := suite.ctx
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	file := types.File{Fid: "expired-failure", Creator: owner, Subscription: "expired-sub",
		Status: "STAGED", Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.ExpiredSubscriptionEnds.Set(ctx, file.Subscription, now-10))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, gomock.Any()).Return(errors.New("POL transfer failed"))
	suite.Require().ErrorContains(suite.keeper.ExpireFile(ctx, file, nil), "POL transfer failed")
	_, err := suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(100_000)))
}

func (suite *KeeperTestSuite) TestMissedChallenge_RemovedAfterFailedExpiry() {
	ctx := suite.ctx.WithBlockHeight(300)
	now := ctx.BlockTime().Unix()
	owner, provider := suite.CreateTestAddress(0), suite.CreateTestAddress(1)
	file := types.File{Fid: "expiry-retry", Creator: owner, Subscription: "expired-sub",
		Status: "STRAY", Start: now - 30, FileSize: 100, Replicas: 2, Providers: []string{provider}}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.IncrementFileCount(ctx))
	suite.Require().NoError(suite.keeper.ExpiredSubscriptionEnds.Set(ctx, file.Subscription, now-10))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	suite.Require().NoError(suite.keeper.SetChallenge(ctx, types.StorageChallenge{
		ChallengeId: "retry", FileId: file.Fid, Provider: provider, DeadlineHeight: 200,
	}))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, gomock.Any()).Return(errors.New("POL transfer failed"))
	suite.keeper.HandleMissedChallenges(ctx)
	_, err := suite.keeper.GetChallenge(ctx, provider, "retry")
	suite.Require().Error(err)
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	suite.keeper.HandleMissedChallenges(ctx)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(100_000)))
}
