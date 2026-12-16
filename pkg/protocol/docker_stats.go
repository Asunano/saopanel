package protocol

import "time"

// Batch stats (P10 T4). The overview asks once for every visible container; the
// agent samples them in parallel and returns partial results, so one dead
// container cannot blank the whole wall.

// DockerActionStatsBatch is the overview's read. It carries a bounded, comma
// separated id/name list in DockerManageRequest.IDs.
const DockerActionStatsBatch = "stats_batch"

// DockerStatsSample is one container's sample. It is the same projection the
// single-container route returns.
type DockerStatsSample = DockerStats

// DockerStatsBatch is the batch answer. Errors name the failed container; the
// remaining samples stay usable.
type DockerStatsBatch struct {
	Samples []DockerStatsSample `json:"samples"`
	ReadAt  time.Time           `json:"read_at"`
	Cached  bool                `json:"cached,omitempty"`
	Skipped []string            `json:"skipped,omitempty"`
	Errors  []string            `json:"errors,omitempty"`
}
