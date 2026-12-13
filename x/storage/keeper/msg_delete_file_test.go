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

func (suite *KeeperTestSuite) TestMsgDeleteFile_SettlesMissingReplicas() {
	server, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner, provider := suite.CreateTestAddress(0), suite.CreateTestAddress(1)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), SpaceAvailable: 1000,
		SpaceUsed: 400, ReplicaSpaceUsed: 300, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.SetProvider(ctx, types.Provider{Address: provider, SpaceUsed: 100}))
	suite.Require().NoError(suite.keeper.SubscriptionProviderBytes.Set(ctx, collections.Join(subID, provider), 100))
	suite.Require().NoError(suite.keeper.LastRewardsTime.Set(ctx, now-10))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	file := types.File{Fid: "stray-delete", Creator: owner, Subscription: subID, Status: "STRAY",
		Start: now - 100, FileSize: 100, Replicas: 4, Providers: []string{provider},
		MissingSince: []int64{now - 40, now - 10}}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.IncrementFileCount(ctx))
	// One never-filled slot and two later vacancies: 100 * (100+40+10).
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 200_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 30_000))).Return(nil)
	_, err = server.DeleteFile(ctx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().NoError(err)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(85_000)))
	sub, err := suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Zero(sub.SpaceUsed)
	suite.True(sub.Credits.Equal(math.NewInt(400 * 3600)))
	updated, err := suite.keeper.GetProvider(ctx, provider)
	suite.Require().NoError(err)
	suite.Zero(updated.SpaceUsed)
	suite.Equal(int64(1_000), updated.CreditDelta)
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_SettlesStagedReplicas() {
	server, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), SpaceAvailable: 1000,
		SpaceUsed: 200, ReplicaSpaceUsed: 100, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	file := types.File{Fid: "staged-delete", Creator: owner, Subscription: subID, Status: "STAGED",
		Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 6_000))).Return(nil)
	_, err = server.DeleteFile(ctx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().NoError(err)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(94_000)))
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_ExpiredSubscription() {
	server, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(-10 * time.Second), SpaceAvailable: 1000, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	file := types.File{Fid: "expired-delete", Creator: owner, Subscription: subID,
		Status: "STAGED", Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 4_000))).Return(nil)
	_, err = server.DeleteFile(ctx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().NoError(err)
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
	suite.Require().NoError(suite.keeper.ExpireSubscriptions(ctx))
	end, err := suite.keeper.ExpiredSubscriptionEnds.Get(ctx, subID)
	suite.Require().NoError(err)
	suite.Equal(now-10, end)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_MissingExpiryRecord() {
	server, ctx := suite.setupMsgServer()
	owner := suite.CreateTestAddress(0)
	file := types.File{Fid: "old-expired-delete", Creator: owner, Subscription: "old-sub",
		Status: "STAGED", Start: ctx.BlockTime().Unix() - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	_, err := server.DeleteFile(ctx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().NoError(err)
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_POLFailureRollsBack() {
	server, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), SpaceAvailable: 1000,
		SpaceUsed: 200, ReplicaSpaceUsed: 100, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(100_000)))
	file := types.File{Fid: "pol-failure", Creator: owner, Subscription: subID, Status: "STAGED",
		Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	suite.bankKeeper.EXPECT().GetBalance(gomock.Any(), types.ModuleAddress, "uatl").
		Return(sdk.NewInt64Coin("uatl", 100_000))
	suite.bankKeeper.EXPECT().SendCoinsFromModuleToModule(gomock.Any(), types.ModuleName,
		types.ProtocolOwnedLiquidityAccountName, sdk.NewCoins(sdk.NewInt64Coin("uatl", 6_000))).Return(errors.New("POL transfer failed"))
	// Cosmos executes messages in a cached context and discards it on error.
	txCtx, _ := ctx.CacheContext()
	_, err = server.DeleteFile(txCtx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().ErrorContains(err, "POL transfer failed")
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	sub, err := suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Equal(int64(200), sub.SpaceUsed)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(100_000)))
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_InsufficientCreditsRollsBack() {
	server, ctx := suite.setupMsgServer()
	now := ctx.BlockTime().Unix()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), SpaceAvailable: 1000,
		SpaceUsed: 200, ReplicaSpaceUsed: 100, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.StorageCreditPool.Set(ctx, math.NewInt(500)))
	file := types.File{Fid: "insufficient-pool", Creator: owner, Subscription: subID, Status: "STAGED",
		Start: now - 30, FileSize: 100, Replicas: 2}
	suite.Require().NoError(suite.keeper.SetNewFile(ctx, file))
	txCtx, _ := ctx.CacheContext()
	_, err = server.DeleteFile(txCtx, &types.MsgDeleteFile{Creator: owner, FileId: file.Fid})
	suite.Require().ErrorIs(err, types.ErrRewardPoolEmpty)
	suite.Require().ErrorContains(err, "missing replica credits 6000 exceed pool credits 500")
	_, err = suite.keeper.GetFile(ctx, file.Fid)
	suite.Require().NoError(err)
	sub, err := suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Equal(int64(200), sub.SpaceUsed)
	pool, err := suite.keeper.StorageCreditPool.Get(ctx)
	suite.Require().NoError(err)
	suite.True(pool.Equal(math.NewInt(500)))
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_Success() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	// Set up a subscription and provider
	end := ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewInt(1_000_000_000_000),
	}
	subId, err := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.SetDefaultStorageSubscriptionId(suite.ctx, creator, subId))

	// Create provider with space
	suite.createTestProvider(provider, 1_000_000_000)

	// Create a file with subscription set
	file := suite.createTestFileWithSub("delete-test-file", creator, subId, 1024*1024, 1, []string{provider})

	// Track subscription provider bytes
	subProvKey := collections.Join(subId, provider)
	suite.Require().NoError(suite.keeper.SubscriptionProviderBytes.Set(suite.ctx, subProvKey, file.FileSize))

	// Delete the file
	msg := &types.MsgDeleteFile{
		Creator: creator,
		FileId:  file.Fid,
	}
	_, err = msgServer.DeleteFile(ctx, msg)
	suite.Require().NoError(err)

	// Verify file is gone
	_, err = suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)

	// Verify subscription provider bytes removed
	_, err = suite.keeper.SubscriptionProviderBytes.Get(suite.ctx, subProvKey)
	suite.Require().Error(err)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_InvalidCreator() {
	msgServer, ctx := suite.setupMsgServer()

	msg := &types.MsgDeleteFile{
		Creator: "invalid_bech32",
		FileId:  "some-file",
	}
	_, err := msgServer.DeleteFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "invalid authority address")
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_FileNotFound() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)

	msg := &types.MsgDeleteFile{
		Creator: creator,
		FileId:  "nonexistent-file",
	}
	_, err := msgServer.DeleteFile(ctx, msg)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_Unauthorized() {
	msgServer, ctx := suite.setupMsgServer()

	owner := suite.CreateTestAddress(0)
	attacker := suite.CreateTestAddress(1)

	file := suite.createTestFile("unauth-file", owner, 1024*1024, 3, []string{})

	msg := &types.MsgDeleteFile{
		Creator: attacker,
		FileId:  file.Fid,
	}
	_, err := msgServer.DeleteFile(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "unauthorized")
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_SubscriptionExpired() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)

	// Past-end subscription
	end := ctx.BlockTime().Add(-1 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime().Add(-24 * time.Hour),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewInt(1_000_000_000_000),
	}
	subId, err := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)
	suite.Require().NoError(err)

	file := suite.createTestFileWithSub("expired-sub-file", creator, subId, 1024*1024, 3, []string{})
	file.Start = end.Unix()
	suite.Require().NoError(suite.keeper.SetFile(ctx, file))

	msg := &types.MsgDeleteFile{
		Creator: creator,
		FileId:  file.Fid,
	}
	_, err = msgServer.DeleteFile(ctx, msg)
	suite.Require().NoError(err)

	_, err = suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().ErrorIs(err, types.ErrFileNotFound)
}

func (suite *KeeperTestSuite) TestMsgDeleteFile_StagedFile() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	provider := suite.CreateTestAddress(1)

	end := ctx.BlockTime().Add(24 * time.Hour)
	sub := types.StorageSubscription{
		Start:          ctx.BlockTime(),
		End:            end,
		SpaceAvailable: 1_000_000_000,
		Credits:        math.NewInt(1_000_000_000_000),
	}
	subId, err := suite.keeper.SetNewStorageSubscription(suite.ctx, creator, sub)

	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.SetDefaultStorageSubscriptionId(suite.ctx, creator, subId))

	suite.createTestProvider(provider, 1_000_000_000)

	// Create a STAGED file (no providers, subscription set)
	file := types.File{
		Fid:          "staged-file",
		Creator:      creator,
		Subscription: subId,
		Status:       "STAGED",
		FileSize:     1024 * 1024,
		Replicas:     3,
		Start:        ctx.BlockTime().Unix(),
	}
	suite.Require().NoError(suite.keeper.SetNewFile(suite.ctx, file))
	suite.Require().NoError(suite.keeper.IncrementFileCount(suite.ctx))

	msg := &types.MsgDeleteFile{
		Creator: creator,
		FileId:  file.Fid,
	}
	_, err = msgServer.DeleteFile(ctx, msg)
	suite.Require().NoError(err)

	// File should be removed
	_, err = suite.keeper.GetFile(suite.ctx, file.Fid)
	suite.Require().Error(err)
}
