package filetree

import (
	"math/rand"

	"github.com/cosmos/cosmos-sdk/types/module"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	"github.com/cosmos/cosmos-sdk/x/simulation"

	filetreesimulation "github.com/atlas-depin/atlas/x/filetree/simulation"
	"github.com/atlas-depin/atlas/x/filetree/types"
)

// GenerateGenesisState creates a randomized GenState of the module.
func (AppModule) GenerateGenesisState(simState *module.SimulationState) {
	accs := make([]string, len(simState.Accounts))
	for i, acc := range simState.Accounts {
		accs[i] = acc.Address.String()
	}
	filetreeGenesis := types.GenesisState{
		Params: types.DefaultParams(),
	}
	simState.GenState[types.ModuleName] = simState.Cdc.MustMarshalJSON(&filetreeGenesis)
}

// RegisterStoreDecoder registers a decoder.
func (am AppModule) RegisterStoreDecoder(_ simtypes.StoreDecoderRegistry) {}

// WeightedOperations returns the all the gov module operations with their respective weights.
func (am AppModule) WeightedOperations(simState module.SimulationState) []simtypes.WeightedOperation {
	operations := make([]simtypes.WeightedOperation, 0)
	const (
		opWeightMsgPostNode          = "op_weight_msg_filetree"
		defaultWeightMsgPostNode int = 100
	)

	var weightMsgPostNode int
	simState.AppParams.GetOrGenerate(opWeightMsgPostNode, &weightMsgPostNode, nil,
		func(_ *rand.Rand) {
			weightMsgPostNode = defaultWeightMsgPostNode
		},
	)
	operations = append(operations, simulation.NewWeightedOperation(
		weightMsgPostNode,
		filetreesimulation.SimulateMsgPostNode(am.authKeeper, am.bankKeeper, am.keeper, simState.TxConfig),
	))
	const (
		opWeightMsgDeleteNode          = "op_weight_msg_filetree"
		defaultWeightMsgDeleteNode int = 100
	)

	var weightMsgDeleteNode int
	simState.AppParams.GetOrGenerate(opWeightMsgDeleteNode, &weightMsgDeleteNode, nil,
		func(_ *rand.Rand) {
			weightMsgDeleteNode = defaultWeightMsgDeleteNode
		},
	)
	operations = append(operations, simulation.NewWeightedOperation(
		weightMsgDeleteNode,
		filetreesimulation.SimulateMsgDeleteNode(am.authKeeper, am.bankKeeper, am.keeper, simState.TxConfig),
	))

	return operations
}

// ProposalMsgs returns msgs used for governance proposals for simulations.
func (am AppModule) ProposalMsgs(simState module.SimulationState) []simtypes.WeightedProposalMsg {
	return []simtypes.WeightedProposalMsg{}
}
