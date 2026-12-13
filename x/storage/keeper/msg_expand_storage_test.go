package keeper_test

import (
	"time"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atlas-depin/atlas/x/storage/types"
)

func (suite *KeeperTestSuite) TestMsgExpandStorage_WholeGBValidation() {
	server, ctx := suite.setupMsgServer()
	owner := suite.CreateTestAddress(0)
	addr, err := sdk.AccAddressFromBech32(owner)
	suite.Require().NoError(err)
	suite.createTestProvider(owner, 10_000_000_000_000)
	tests := []struct {
		name  string
		days  int64
		bytes int64
		valid bool
	}{
		{"duration only", 1, 0, true},
		{"size only", 0, 1_000_000_000, true},
		{"both", 1, 2_000_000_000, true},
		{"fractional GB", 1, 1_500_000_000, false},
		{"less than GB", 0, 999_999_999, false},
		{"negative days", -1, 0, false},
		{"negative bytes", 0, -1, false},
	}
	for _, tt := range tests {
		suite.Run(tt.name, func() {
			subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
				End: ctx.BlockTime().Add(24 * time.Hour), SpaceAvailable: 3_000_000_000, Credits: math.ZeroInt(),
			})
			suite.Require().NoError(err)
			if tt.valid {
				gb := tt.bytes / 1_000_000_000
				cost := suite.keeper.GetStorageCost(ctx, gb, 1).Add(suite.keeper.GetStorageCost(ctx, 1+gb, tt.days))
				suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, addr, "uatl", cost, types.ModuleName)
			}
			_, err = server.ExpandStorage(ctx, &types.MsgExpandStorage{
				Creator: owner, SubscriptionId: subID, Duration: tt.days, Bytes: tt.bytes,
			})
			if tt.valid {
				suite.Require().NoError(err)
			} else {
				suite.Require().Error(err)
			}
		})
	}
}

func (suite *KeeperTestSuite) TestExpandStorage_RejectsFractionalGB() {
	server, ctx := suite.setupMsgServer()
	owner := suite.CreateTestAddress(0)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: ctx.BlockTime().Add(time.Hour), SpaceAvailable: 3_000_000_000, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	_, err = server.ExpandStorage(ctx, &types.MsgExpandStorage{Creator: owner, SubscriptionId: subID, Bytes: 1_500_000_000})
	suite.Require().ErrorContains(err, "whole number of GB")
	sub, err := suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Equal(int64(3_000_000_000), sub.SpaceAvailable)
}

func (suite *KeeperTestSuite) TestExpandStorage_UpdatesExpiryIndex() {
	server, ctx := suite.setupMsgServer()
	owner := suite.CreateTestAddress(0)
	addr, err := sdk.AccAddressFromBech32(owner)
	suite.Require().NoError(err)
	oldEnd := ctx.BlockTime().Truncate(time.Second).Add(time.Hour)
	subID, err := suite.keeper.SetNewStorageSubscription(ctx, owner, types.StorageSubscription{
		End: oldEnd, SpaceAvailable: 3_000_000_000, Credits: math.ZeroInt(),
	})
	suite.Require().NoError(err)
	cost := suite.keeper.GetStorageCost(ctx, 1, 1)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, addr, "uatl", cost, types.ModuleName)
	_, err = server.ExpandStorage(ctx, &types.MsgExpandStorage{Creator: owner, SubscriptionId: subID, Duration: 1})
	suite.Require().NoError(err)
	newEnd := oldEnd.Add(24 * time.Hour)
	suite.False(suite.keeper.SubscriptionExpiryIndex.Has(ctx, collections.Join3(oldEnd.Unix(), subID, owner)))
	suite.True(suite.keeper.SubscriptionExpiryIndex.Has(ctx, collections.Join3(newEnd.Unix(), subID, owner)))
	suite.Require().NoError(suite.keeper.ExpireSubscriptions(ctx.WithBlockTime(oldEnd.Add(time.Second))))
	_, err = suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.keeper.ExpireSubscriptions(ctx.WithBlockTime(newEnd.Add(time.Second))))
	_, err = suite.keeper.GetStorageSubscription(ctx, owner, subID)
	suite.Require().ErrorIs(err, types.ErrSubscriptionNotFound)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Success_ExtendDurationOnly() {
	msgServer, ctx := suite.setupMsgServer()

	// Create test address
	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create initial subscription (30 days, 1TB)
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	// Get the created subscription to verify initial state
	initialSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)
	initialEnd := initialSub.End

	// Expand by adding 15 more days (duration only)
	additionalDays := int64(15)
	additionalBytes := int64(0)

	// Mock payment for expansion
	expansionCost := suite.keeper.GetStorageCost(suite.ctx, (initialBytes+additionalBytes)/1_000_000_000, additionalDays)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", expansionCost, types.ModuleName)

	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       additionalDays,
		Bytes:          additionalBytes,
	}
	expandResponse, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().NoError(err)
	suite.Require().NotNil(expandResponse)

	// Verify subscription was updated correctly
	updatedSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// End time should be extended by 15 days
	expectedEnd := initialEnd.Add(time.Duration(additionalDays) * 24 * time.Hour)
	suite.Require().Equal(expectedEnd, updatedSub.End)
	// Space available should remain the same
	suite.Require().Equal(initialSub.SpaceAvailable, updatedSub.SpaceAvailable)
	// Credits should increase
	suite.Require().True(updatedSub.Credits.GT(initialSub.Credits))

	// Verify response
	suite.Require().Equal(buyResponse.SubscriptionId, expandResponse.SubscriptionId)
	suite.Require().Equal(expectedEnd.Unix(), expandResponse.NewExpiration)
	suite.Require().Equal(initialSub.SpaceAvailable, expandResponse.NewSpaceAvailable)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Success_IncreaseSpaceOnly() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create initial subscription (30 days, 1TB)
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	initialSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// Expand by adding 2TB more space
	additionalDays := int64(0)
	additionalBytes := int64(2_000_000_000_000)
	additionalGB := additionalBytes / 1_000_000_000

	// Mock payment for expansion
	expansionCost := suite.keeper.GetStorageCost(suite.ctx, additionalGB, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", expansionCost, types.ModuleName)

	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       additionalDays,
		Bytes:          additionalBytes,
	}
	expandResponse, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().NoError(err)

	// Verify subscription was updated correctly
	updatedSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// Space available should increase by additionalBytes * 3
	expectedSpaceAvailable := initialSub.SpaceAvailable + (additionalBytes * 3)
	suite.Require().Equal(expectedSpaceAvailable, updatedSub.SpaceAvailable)
	// End time should remain the same
	suite.Require().Equal(initialSub.End, updatedSub.End)
	// Credits should increase
	suite.Require().True(updatedSub.Credits.GT(initialSub.Credits))

	// Verify response
	suite.Require().Equal(expectedSpaceAvailable, expandResponse.NewSpaceAvailable)
	suite.Require().Equal(initialSub.End.Unix(), expandResponse.NewExpiration)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Success_ExtendBothDurationAndSpace() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create initial subscription (30 days, 1TB)
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	initialSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// Expand by adding 15 days and 2TB space
	additionalDays := int64(15)
	additionalBytes := int64(2_000_000_000_000)
	additionalGB := additionalBytes / 1_000_000_000

	// Mock payment for expansion
	e1 := suite.keeper.GetStorageCost(suite.ctx, additionalGB, initialDuration)                           // expansion
	e2 := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000+additionalGB, additionalDays) // duration
	expansionCost := e1.Add(e2)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", expansionCost, types.ModuleName)

	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       additionalDays,
		Bytes:          additionalBytes,
	}
	expandResponse, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().NoError(err)

	// Verify subscription was updated correctly
	updatedSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// End time should be extended by 15 days
	expectedEnd := initialSub.End.Add(time.Duration(additionalDays) * 24 * time.Hour)
	suite.Require().Equal(expectedEnd, updatedSub.End)

	// Space available should increase by additionalBytes * 3
	expectedSpaceAvailable := initialSub.SpaceAvailable + (additionalBytes * 3)
	suite.Require().Equal(expectedSpaceAvailable, updatedSub.SpaceAvailable)

	// Credits should increase
	expectedCredits := math.NewInt(initialBytes + additionalBytes).MulRaw(3).MulRaw(initialDuration*86400 + additionalDays*86400)
	suite.Require().Equal(expectedCredits, updatedSub.Credits)

	// Verify response
	suite.Require().Equal(expectedEnd.Unix(), expandResponse.NewExpiration)
	suite.Require().Equal(expectedSpaceAvailable, expandResponse.NewSpaceAvailable)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_SubscriptionNotFound() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)

	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: "nonexistent_id",
		Duration:       10,
		Bytes:          1_000_000_000_000,
	}

	_, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "subscription")
	suite.Require().Contains(err.Error(), "not found")
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_SubscriptionExpired() {
	msgServer, ctx := suite.setupMsgServer()
	creator := suite.CreateTestAddress(0)

	// Create a subscription that expires in 1 day
	expiredEnd := suite.ctx.BlockTime().Add(-24 * time.Hour) // Already expired
	subscriptionId := "test_expired_id"

	// Create expired subscription directly
	expiredSub := types.StorageSubscription{
		Id:             subscriptionId,
		Start:          suite.ctx.BlockTime().AddDate(0, -1, 0),
		End:            expiredEnd,
		SpaceAvailable: 3_000_000_000_000, // 1TB * 3
		SpaceUsed:      0,
		Credits:        math.NewInt(100_000_000_000),
	}
	err := suite.keeper.SetStorageSubscription(ctx, creator, expiredSub)
	suite.Require().NoError(err)

	// Try to expand expired subscription
	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: subscriptionId,
		Duration:       10,
		Bytes:          1_000_000_000_000,
	}

	_, err = msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Equal(types.ErrSubscriptionExpired, err)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_InvalidCreatorAddress() {
	msgServer, ctx := suite.setupMsgServer()

	expandMsg := &types.MsgExpandStorage{
		Creator:        "invalid_bech32_address",
		SubscriptionId: "some_id",
		Duration:       10,
		Bytes:          1_000_000_000_000,
	}

	_, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "invalid authority address")
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_ZeroDurationBytes() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create a valid subscription first
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	initialSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)

	// Expand subscription by 0 more seconds and 0 more bytes
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", math.ZeroInt(), types.ModuleName)
	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       0,
		Bytes:          0,
	}
	expandResponse, err := msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().NoError(err)
	suite.Require().NotNil(expandResponse)

	// Verify subscription was updated correctly
	updatedSub, err := suite.keeper.GetStorageSubscription(ctx, creator, buyResponse.SubscriptionId)
	suite.Require().NoError(err)
	suite.Require().Equal(initialSub.End, updatedSub.End)
	suite.Require().Equal(initialSub.SpaceAvailable, updatedSub.SpaceAvailable)
	suite.Require().True(updatedSub.Credits.Equal(initialSub.Credits))

	// Verify response
	suite.Require().Equal(buyResponse.SubscriptionId, expandResponse.SubscriptionId)
	suite.Require().Equal(initialSub.End.Unix(), expandResponse.NewExpiration)
	suite.Require().Equal(initialSub.SpaceAvailable, expandResponse.NewSpaceAvailable)
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_InvalidDuration() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create a valid subscription first
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	// Try to expand with invalid duration (0 days)
	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       -1,
		Bytes:          0,
	}

	_, err = msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "failed to validate expansion request")
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_InvalidBytes() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create a valid subscription first
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	// Try to expand with invalid duration (0 days)
	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       0,
		Bytes:          -1,
	}

	_, err = msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "failed to validate expansion request")
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_InsufficientFunds() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create initial subscription
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	// Mock failed payment for expansion
	additionalDays := int64(15)
	additionalBytes := int64(1_000_000_000_000)
	additionalGB := additionalBytes / 1_000_000_000

	e1 := suite.keeper.GetStorageCost(suite.ctx, additionalGB, initialDuration)                           // expansion
	e2 := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000+additionalGB, additionalDays) // duration
	expansionCost := e1.Add(e2)
	suite.helpers.Bank.MockFailedPayment(suite.bankKeeper, creatorAddr, "uatl", expansionCost, types.ModuleName, "insufficient funds")

	expandMsg := &types.MsgExpandStorage{
		Creator:        creator,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       additionalDays,
		Bytes:          additionalBytes,
	}

	_, err = msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "failed to send payment")
}

func (suite *KeeperTestSuite) TestMsgExpandStorage_Error_DifferentCreator() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)
	otherUser := suite.CreateTestAddress(1)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	suite.createTestProvider(creator, 10_000_000_000_000_000)

	// Create initial subscription for creator
	initialDuration := int64(30)
	initialBytes := int64(1_000_000_000_000)
	initialCost := suite.keeper.GetStorageCost(suite.ctx, initialBytes/1_000_000_000, initialDuration)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", initialCost, types.ModuleName)

	buyMsg := &types.MsgBuyStorage{
		Creator:  creator,
		Duration: initialDuration,
		Bytes:    initialBytes,
	}
	buyResponse, err := msgServer.BuyStorage(ctx, buyMsg)
	suite.Require().NoError(err)

	// Try to expand with different creator (should fail when getting subscription)
	expandMsg := &types.MsgExpandStorage{
		Creator:        otherUser,
		SubscriptionId: buyResponse.SubscriptionId,
		Duration:       10,
		Bytes:          1_000_000_000_000,
	}

	_, err = msgServer.ExpandStorage(ctx, expandMsg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "not found")
}
