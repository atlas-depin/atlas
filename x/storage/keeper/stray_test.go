package keeper

import (
	"testing"

	"github.com/atlas-depin/atlas/x/storage/types"
	"github.com/stretchr/testify/require"
)

func TestClaimMissingReplica(t *testing.T) {
	file := types.File{Fid: "file", Start: 50, Replicas: 3, Providers: []string{"a"}, MissingSince: []int64{80}}
	// One vacancy dates from upload and the other began at 80.
	duration, err := claimMissingReplica(&file, 100)
	require.NoError(t, err)
	require.Equal(t, int64(50), duration)
	require.Equal(t, []int64{80}, file.MissingSince)
	file.Providers = append(file.Providers, "b")
	duration, err = claimMissingReplica(&file, 110)
	require.NoError(t, err)
	require.Equal(t, int64(30), duration)
	require.Empty(t, file.MissingSince)
	file.Providers = append(file.Providers, "c")
	_, err = claimMissingReplica(&file, 110)
	require.Error(t, err)
}

func TestClaimMissingReplicaRejectsFutureTimestamp(t *testing.T) {
	file := types.File{Fid: "file", Replicas: 1, MissingSince: []int64{120}}
	_, err := claimMissingReplica(&file, 100)
	require.Error(t, err)
	require.Equal(t, []int64{120}, file.MissingSince)
}
