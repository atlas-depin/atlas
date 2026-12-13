package keeper

import (
	"fmt"

	"cosmossdk.io/math"

	"github.com/atlas-depin/atlas/x/storage/types"
)

// missingReplicaCredits accounts for all vacancies up to the given time.
func missingReplicaCredits(file types.File, now int64) (math.Int, error) {
	missing := int64(file.Replicas) - int64(len(file.Providers))
	if missing < 0 || int64(len(file.MissingSince)) > missing || file.FileSize < 0 {
		return math.Int{}, fmt.Errorf("invalid missing replica accounting for file %s", file.Fid)
	}
	seconds := math.ZeroInt()
	neverFilled := missing - int64(len(file.MissingSince))
	if neverFilled > 0 {
		if file.Start > now {
			return math.Int{}, fmt.Errorf("file start is in the future for file %s", file.Fid)
		}
		seconds = math.NewInt(now).SubRaw(file.Start).MulRaw(neverFilled)
	}
	for _, start := range file.MissingSince {
		if start > now {
			return math.Int{}, fmt.Errorf("missing replica timestamp is in the future for file %s", file.Fid)
		}
		seconds = seconds.Add(math.NewInt(now).SubRaw(start))
	}
	return seconds.MulRaw(file.FileSize), nil
}

// A vacancy not in MissingSince has never had a provider and starts at upload.
func claimMissingReplica(file *types.File, now int64) (int64, error) {
	missing := int(file.Replicas) - len(file.Providers)
	if missing <= 0 || len(file.MissingSince) > missing {
		return 0, fmt.Errorf("invalid missing replica count for file %s", file.Fid)
	}
	start := int64(0)
	index := -1
	if missing > len(file.MissingSince) {
		start = file.Start
	}
	for i, t := range file.MissingSince {
		if (index == -1 && missing == len(file.MissingSince)) || t < start {
			start, index = t, i
		}
	}
	if start > now {
		return 0, fmt.Errorf("missing replica timestamp is in the future for file %s", file.Fid)
	}
	if index >= 0 {
		file.MissingSince = append(file.MissingSince[:index], file.MissingSince[index+1:]...)
	}
	return now - start, nil
}
