package keeper

import (
	"fmt"

	"github.com/atlas-depin/atlas/x/storage/types"
)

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
