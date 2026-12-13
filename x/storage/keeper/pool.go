package keeper

import (
	"context"
	"github.com/atlas-depin/atlas/x/storage/types"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

/*
Helper function for credit reward distribution from the module to a given receiver.
*/
func (k Keeper) DistributeCreditReward(ctx context.Context, credits math.Int, receiver string) error {
	cpool, err := k.StorageCreditPool.Get(ctx)
	if err != nil {
		return err
	}
	if cpool.LTE(math.ZeroInt()) {
		return types.ErrRewardPoolEmpty
	}
	if credits.GT(cpool) {
		return errorsmod.Wrapf(types.ErrRewardPoolEmpty, "reward credits %s exceed pool credits %s", credits, cpool)
	}
	tpool := k.bankKeeper.GetBalance(ctx, types.ModuleAddress, "uatl")
	tokens := sdk.NewCoin(
		tpool.Denom,
		tpool.Amount.Mul(credits).Quo(cpool),
	)

	cpool = cpool.Sub(credits)
	if err = k.StorageCreditPool.Set(ctx, cpool); err != nil {
		// ctx.Logger().Error(fmt.Sprintf("Failed to burn %d storage credits", cpool.Int64()))
		return err
	}

	if receiver == types.ProtocolOwnedLiquidityAccountName {
		if err = k.bankKeeper.SendCoinsFromModuleToModule(
			ctx,
			types.ModuleName,
			types.ProtocolOwnedLiquidityAccountName,
			sdk.NewCoins(tokens),
		); err != nil {
			// ctx.Logger().Error(fmt.Sprintf("Failed to distribute rewards to POL"))
			return err
		}
	} else {
		receiverAddr, addrErr := sdk.AccAddressFromBech32(receiver)
		if addrErr != nil {
			return addrErr
		}
		if err = k.bankKeeper.SendCoinsFromModuleToAccount(
			ctx,
			types.ModuleName,
			receiverAddr,
			sdk.NewCoins(tokens),
		); err != nil {
			// ctx.Logger().Error(fmt.Sprintf("Failed to distribute rewards to %s.", receiver))
			return err
		}
	}

	return nil
}
