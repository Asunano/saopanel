package protocol

// Image lifecycle beyond list/pull: tag, push, export, import and build. Push
// and build are asynchronous because they take minutes; export and import are
// files on the panel's own tree (the docker module is co-located by design).

const (
	DockerActionImageTag    = "image.tag"
	DockerActionImagePush   = "image.push"
	DockerActionPushStatus  = "push.status"
	DockerActionPushCancel  = "push.cancel"
	DockerActionImageSave   = "image.save"
	DockerActionImageLoad   = "image.load"
	DockerActionImageBuild  = "image.build"
	DockerActionBuildStatus = "build.status"
	DockerActionBuildCancel = "build.cancel"
)

// DockerImageTagResult reports a new reference pointing at the same image.
type DockerImageTagResult struct {
	Source string `json:"source"`
	Target string `json:"target"`
	ID     string `json:"id,omitempty"`
}

// DockerImageSaveResult reports an exported tar on the panel's disk.
type DockerImageSaveResult struct {
	Reference string `json:"reference"`
	Name      string `json:"name"`
	Bytes     int64  `json:"bytes"`
	Path      string `json:"path"`
}

// DockerImageLoadResult reports an imported archive.
type DockerImageLoadResult struct {
	Bytes     int64    `json:"bytes"`
	Loaded    []string `json:"loaded"`
	Output    string   `json:"output,omitempty"`
	Truncated bool     `json:"truncated"`
}

// DockerPushProgress is one registry push, polled like a pull.
type DockerPushProgress struct {
	Reference    string  `json:"reference"`
	Registry     string  `json:"registry,omitempty"`
	Running      bool    `json:"running"`
	Done         bool    `json:"done"`
	Failed       bool    `json:"failed"`
	Canceled     bool    `json:"canceled"`
	Error        string  `json:"error,omitempty"`
	StartedAt    int64   `json:"started_at,omitempty"`
	FinishedAt   int64   `json:"finished_at,omitempty"`
	Phase        string  `json:"phase"` // preparing | pushing | done
	Percent      float64 `json:"percent"`
	LayersTotal  int     `json:"layers_total"`
	LayersDone   int     `json:"layers_done"`
	BytesCurrent int64   `json:"bytes_current"`
	BytesTotal   int64   `json:"bytes_total"`
	Status       string  `json:"status,omitempty"`
}

// DockerBuildProgress is one image build. Output keeps the tail of the build
// log so a failure explains itself.
type DockerBuildProgress struct {
	Tag        string `json:"tag"`
	Running    bool   `json:"running"`
	Done       bool   `json:"done"`
	Failed     bool   `json:"failed"`
	Canceled   bool   `json:"canceled"`
	Error      string `json:"error,omitempty"`
	StartedAt  int64  `json:"started_at,omitempty"`
	FinishedAt int64  `json:"finished_at,omitempty"`
	Output     string `json:"output,omitempty"`
	ImageID    string `json:"image_id,omitempty"`
	Truncated  bool   `json:"truncated"`
}

// Push and build phases.
const (
	DockerPushPhasePreparing = "preparing"
	DockerPushPhasePushing   = "pushing"
	DockerPushPhaseDone      = "done"
)
