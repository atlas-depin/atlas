package app

import (
	"context"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/atlas-depin/atlas/app/upgrades"
)

const StrayRewardsUpgrade = "stray-rewards-v1"

func (app *App) registerUpgradeHandlers() {
	app.UpgradeKeeper.SetUpgradeHandler(StrayRewardsUpgrade, func(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		if err := upgrades.ReconcileProviderSpace(app.StorageKeeper, sdk.UnwrapSDKContext(ctx)); err != nil {
			return nil, err
		}
		return app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
	})
}
