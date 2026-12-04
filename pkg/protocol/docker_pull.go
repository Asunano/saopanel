package protocol

// Image pull, sync and async. The types live here rather than in docker.go so
// the docker wire file stays inside the file budget.

// DockerPullResult is the outcome of a pull. The daemon's progress stream is
// consumed on the agent; only the final status crosses the link.
type DockerPullResult struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
	ID        string `json:"id,omitempty"`
	Digest    string `json:"digest,omitempty"`
}

// DockerPullProgress is one image pull, live. The agent owns the only copy and
// the page polls it, so a multi-minute pull is observable instead of a spinner.
type DockerPullProgress struct {
	Reference    string            `json:"reference"`
	Running      bool              `json:"running"`
	Done         bool              `json:"done"`
	Failed       bool              `json:"failed"`
	Canceled     bool              `json:"canceled"`
	Error        string            `json:"error,omitempty"`
	StartedAt    int64             `json:"started_at,omitempty"`
	FinishedAt   int64             `json:"finished_at,omitempty"`
	Phase        string            `json:"phase"` // resolving | downloading | extracting | done
	Percent      float64           `json:"percent"`
	LayersTotal  int               `json:"layers_total"`
	LayersDone   int               `json:"layers_done"`
	BytesCurrent int64             `json:"bytes_current"`
	BytesTotal   int64             `json:"bytes_total"`
	Status       string            `json:"status,omitempty"`
	Result       *DockerPullResult `json:"result,omitempty"`
}

// Pull phases.
const (
	DockerPullPhaseResolving   = "resolving"
	DockerPullPhaseDownloading = "downloading"
	DockerPullPhaseExtracting  = "extracting"
	DockerPullPhaseDone        = "done"
)
