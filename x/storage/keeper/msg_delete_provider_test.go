package keeper_test

import (
	"github.com/atlas-depin/atlas/x/storage/types"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/golang/mock/gomock"
)

func (suite *KeeperTestSuite) TestDeleteProvider_Success() {
	msgServer, ctx := suite.setupMsgServer()
	params, _ := suite.keeper.Params.Get(ctx)

	creator := suite.CreateTestAddress(0)
	creatorAddr, err := sdk.AccAddressFromBech32(creator)
	suite.Require().NoError(err)

	// Register a provider first
	deposit := math.NewInt(params.ProviderDeposit)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", deposit, types.ProviderDepositAccountName)
	regMsg := &types.MsgRegisterProvider{
		Creator:  creator,
		Hostname: "test-provider",
		Capacity: 1_000_000_000_000,
	}
	_, err = msgServer.RegisterProvider(ctx, regMsg)
	suite.Require().NoError(err)

	// Mock the refund from the module back to the provider
	suite.bankKeeper.EXPECT().
		SendCoinsFromModuleToAccount(
			gomock.Any(),
			types.ProviderDepositAccountName,
			creatorAddr,
			sdk.NewCoins(sdk.NewCoin("uatl", deposit)),
		).
		Return(nil)

	// Delete the provider
	delMsg := &types.MsgDeleteProvider{
		Creator: creator,
	}
	_, err = msgServer.DeleteProvider(ctx, delMsg)
	suite.Require().NoError(err)

	// Verify provider is gone
	_, err = suite.keeper.GetProvider(ctx, creator)
	suite.Require().ErrorIs(err, types.ErrProviderNotFound)

	// The old address cannot register again, but a new address can.
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, creatorAddr, "uatl", deposit, types.ProviderDepositAccountName)
	_, err = msgServer.RegisterProvider(ctx, regMsg)
	suite.Require().ErrorIs(err, types.ErrProviderAddressRetired)
	newCreator := suite.CreateTestAddress(1)
	newAddr, err := sdk.AccAddressFromBech32(newCreator)
	suite.Require().NoError(err)
	suite.helpers.Bank.MockSuccessfulPayment(suite.bankKeeper, newAddr, "uatl", deposit, types.ProviderDepositAccountName)
	_, err = msgServer.RegisterProvider(ctx, &types.MsgRegisterProvider{
		Creator: newCreator, Hostname: "new-provider", Capacity: 1_000_000_000_000,
	})
	suite.Require().NoError(err)
	providers, err := suite.keeper.GetAllProviders(ctx)
	suite.Require().NoError(err)
	suite.Require().Len(providers, 1)
	suite.Equal(newCreator, providers[0].Address)
	var iterated []string
	suite.Require().NoError(suite.keeper.IterateAllProviders(ctx, func(address string, _ types.Provider) bool {
		iterated = append(iterated, address)
		return false
	}))
	suite.Equal([]string{newCreator}, iterated)
}

func (suite *KeeperTestSuite) TestDeleteProvider_InvalidCreator() {
	msgServer, ctx := suite.setupMsgServer()

	msg := &types.MsgDeleteProvider{
		Creator: "invalid_bech32",
	}
	_, err := msgServer.DeleteProvider(ctx, msg)
	suite.Require().Error(err)
	suite.Require().Contains(err.Error(), "invalid authority address")
}

func (suite *KeeperTestSuite) TestDeleteProvider_NotFound() {
	msgServer, ctx := suite.setupMsgServer()

	creator := suite.CreateTestAddress(0)

	// No provider registered: the handler must reject before any refund is
	// attempted. No bank mock is set up, so an unexpected SendCoins call
	// would fail the test.
	delMsg := &types.MsgDeleteProvider{
		Creator: creator,
	}
	_, err := msgServer.DeleteProvider(ctx, delMsg)
	suite.Require().ErrorIs(err, types.ErrProviderNotFound)
}
