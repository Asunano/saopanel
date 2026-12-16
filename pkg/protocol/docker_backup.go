package protocol

// P12-1: a Docker Compose project backup bundle. The format string is the wire
// and archive contract; a reader must refuse a format it does not know.
//
// The manifest is deliberately self-describing: every byte the bundle carries
// has a SHA256, and every thing the exporter could not carry is named in
// unsupported. Import (P12-3) will validate this document before writing
// anything, so no field may be inferred from a path.

const DockerBackupFormatV1 = "saopanel-docker-backup/v1"

// Bundle kinds. An empty Kind is a project bundle (the original P12-1 shape);
// "container" marks a bundle synthesized from one standalone container's
// inspect. Import treats both as a project bundle: the synthesized compose file
// is what makes the container reconstructable.
const (
	DockerBackupKindProject   = "project"
	DockerBackupKindContainer = "container"
)

// DockerBackupSource identifies the machine and runtime that produced a bundle.
type DockerBackupSource struct {
	Hostname      string `json:"hostname"`
	PanelVersion  string `json:"panel_version,omitempty"`
	DockerVersion string `json:"docker_version,omitempty"`
	Arch          string `json:"arch"`
}

// DockerBackupFile is one compose-side file and its archive path.
type DockerBackupFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// DockerBackupImage is one deduplicated image tar. Refs keeps every compose
// reference that resolved to the same image ID; Archive is the one tar written.
type DockerBackupImage struct {
	Ref      string   `json:"ref"`
	Refs     []string `json:"refs,omitempty"`
	ID       string   `json:"id"`
	Digest   string   `json:"digest,omitempty"`
	Platform string   `json:"platform,omitempty"`
	Archive  string   `json:"archive"`
	SHA256   string   `json:"sha256"`
	Bytes    int64    `json:"bytes"`
}

// DockerBackupVolume is one local named volume's gzip tar.
type DockerBackupVolume struct {
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes"`
}

// DockerBackupBind is one project-relative bind. Source is the compose spelling
// (for example "./data"); Archive is the directory prefix inside the bundle.
// SHA256 covers the deterministic file listing, not the directory bytes.
type DockerBackupBind struct {
	Source  string `json:"source"`
	Archive string `json:"archive"`
	Mode    string `json:"mode"`
	UID     int    `json:"uid"`
	GID     int    `json:"gid"`
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes"`
	Files   int    `json:"files"`
}

// DockerBackupManifest is manifest.json. Consistent records whether the
// exporter kept the compose project stopped while it read volumes and binds
// (or found nothing running). An online export leaves it false and adds a
// warning, because volume/bind data may then be inconsistent. Import must
// surface that fact rather than assume a clean stop.
type DockerBackupManifest struct {
	Format        string               `json:"format"`
	CreatedAt     string               `json:"created_at"`
	Source        DockerBackupSource   `json:"source"`
	Project       string               `json:"project"`
	ProjectDir    string               `json:"project_dir"`
	Services      []string             `json:"services"`
	Files         []DockerBackupFile   `json:"files"`
	Images        []DockerBackupImage  `json:"images"`
	Volumes       []DockerBackupVolume `json:"volumes"`
	Binds         []DockerBackupBind   `json:"binds"`
	ComposeSHA256 string               `json:"compose_sha256"`
	Consistent    bool                 `json:"consistent"`
	// Kind is empty for a project bundle, "container" for a bundle generated
	// from one standalone container's inspect. ContainerName is the original
	// container name; the generated compose carries it as container_name.
	Kind          string   `json:"kind,omitempty"`
	ContainerName string   `json:"container_name,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	Unsupported   []string `json:"unsupported,omitempty"`
}

// DockerBackupExportRequest is the optional body of the project export.
// Password empty keeps the plain .tar.gz; a non-empty password wraps the
// finished archive in the encrypted container and names it .tar.gz.enc.
// Password is never stored in the manifest, the archive or the result.
//
// Stop is a pointer so an absent field takes the default. The default is true:
// consistency wins for a migration bundle, and the agent stops only this
// compose project, exports, then starts it again if it was running.
type DockerBackupExportRequest struct {
	Password string `json:"password,omitempty"`
	Stop     *bool  `json:"stop,omitempty"`
}

// ShouldStop reports the effective consistency choice, defaulting to true.
func (r DockerBackupExportRequest) ShouldStop() bool {
	return r.Stop == nil || *r.Stop
}

// DockerBackupExportResult is the POST answer. It carries no absolute path: the
// panel needs only the name for the download route, and the agent's filesystem
// layout must not cross the API boundary. Encrypted says whether Name ends in
// .tar.gz.enc, so a client does not have to parse the suffix.
type DockerBackupExportResult struct {
	Project   string               `json:"project"`
	Name      string               `json:"name"`
	Bytes     int64                `json:"bytes"`
	SHA256    string               `json:"sha256"`
	Encrypted bool                 `json:"encrypted"`
	Manifest  DockerBackupManifest `json:"manifest"`
}

// DockerBackupContainerExportResult is the POST answer for a standalone
// container export. Container is the resolved container name (the export may
// be requested by id), and it is the directory name and download route segment.
type DockerBackupContainerExportResult struct {
	Container string               `json:"container"`
	Name      string               `json:"name"`
	Bytes     int64                `json:"bytes"`
	SHA256    string               `json:"sha256"`
	Encrypted bool                 `json:"encrypted"`
	Manifest  DockerBackupManifest `json:"manifest"`
}
