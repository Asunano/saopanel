package agentcore

// The wire shapes of the site surface: what the panel sends and what the agent
// answers. They live apart from the operations so the handlers stay under the
// file budget, and because they are the part the panel's client mirrors.

// SiteReadResult is the answer to site.read.
type SiteReadResult struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Dump string `json:"dump,omitempty"`
	Bin  string `json:"bin,omitempty"`
}

// SiteApplyRequest is one rendered file plus the root it needs.
type SiteApplyRequest struct {
	ID   string `json:"id"`
	Conf string `json:"conf"`
	Root string `json:"root,omitempty"`
}

// SiteApplyResult is the answer to site.apply and site.delete.
type SiteApplyResult struct {
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Msg        string `json:"msg,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	Backup     string `json:"backup,omitempty"`
	Restored   bool   `json:"restored,omitempty"`
	Output     string `json:"output,omitempty"`
	// SHA256 is the digest of the file that is on disk after the call.
	//
	// The panel needs it because a change is a transaction that spans two
	// machines: the panel writes what the agent wrote, so it has to know what
	// the agent wrote. Without the digest the panel would have to read the
	// file back, and the panel may not have access to the node's disk at all.
	SHA256 string `json:"sha256,omitempty"`
	// Snapshot is the path of the copy of the previous file, when there was
	// one. The panel records it as the version's base.
	Snapshot string `json:"snapshot,omitempty"`
}

// SiteStatResult is the answer to site.stat: what is on disk right now.
//
// It exists because the panel cannot read the node's disk. A remote agent
// lives on another machine, so "what does the configuration file say" is a
// question only the agent can answer, and a crash-recovery routine that
// assumed the panel could read the file would work on a laptop and break on
// every real deployment.
type SiteStatResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Exists bool   `json:"exists,omitempty"`
	// SHA256 is the digest of the file on disk, empty when there is no file.
	SHA256 string `json:"sha256,omitempty"`
	// Size is the file's length in bytes.
	Size int64 `json:"size,omitempty"`
	// ConfigPath is where the file would be.
	ConfigPath string `json:"config_path,omitempty"`
}

// SiteArchiveRequest asks for a site's configuration to be moved into the
// trash.
type SiteArchiveRequest struct {
	ID string `json:"id"`
}

// SiteArchiveResult is the answer to site.archive and site.unarchive.
//
// Restored says the file went back where it came from. It is the difference
// between "the archive did not happen" and "the archive did not happen and
// the site is broken as well".
type SiteArchiveResult struct {
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Msg        string `json:"msg,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	// TrashPath is where the file now lives, when it moved.
	TrashPath string `json:"trash_path,omitempty"`
	// Restored is set when the file was put back.
	Restored bool   `json:"restored,omitempty"`
	Output   string `json:"output,omitempty"`
}

// SitePurgeTrashRequest asks for a trashed configuration to be removed for
// good.
type SitePurgeTrashRequest struct {
	ID string `json:"id"`
}

// SitePurgeTrashResult is the answer to site.purgeTrash.
//
// Purged says a file was actually removed. The web root is never part of it:
// the directory is the operator's data, and the panel has no business
// deleting content because a site was deleted.
type SitePurgeTrashResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Purged bool   `json:"purged,omitempty"`
	Output string `json:"output,omitempty"`
}

// SiteSwapRequest moves a staged tree into a site root after a backup restore
// or clone. The old root is renamed aside, never deleted, so a configuration
// failure can put it back.
type SiteSwapRequest struct {
	TargetRoot string `json:"target_root"`
	StagedRoot string `json:"staged_root"`
	StagingDir string `json:"staging_dir"`
	OldRoot    string `json:"old_root"`
	HadOld     bool   `json:"had_old"`
}

// SiteSwapResult reports whether the staged tree is now serving.
type SiteSwapResult struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Msg     string `json:"msg,omitempty"`
	OldRoot string `json:"old_root,omitempty"`
}

// SiteRollbackSwapRequest puts the previous root back after the configuration
// step failed. FailedRoot is where the rejected new tree is moved.
type SiteRollbackSwapRequest struct {
	TargetRoot string `json:"target_root"`
	OldRoot    string `json:"old_root"`
	FailedRoot string `json:"failed_root"`
	HadOld     bool   `json:"had_old"`
}

// SiteRollbackSwapResult reports whether the old tree is serving again.
type SiteRollbackSwapResult struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
}

// SiteRemoveRootRequest asks the agent to discard one of its own temporary
// trees (old, failed, or staging). It refuses any other name.
type SiteRemoveRootRequest struct {
	Path string `json:"path"`
}

// SiteRemoveRootResult reports whether the tree is gone.
type SiteRemoveRootResult struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
}

// SiteWebAppRequest installs a prepared Web App payload into a site root.
type SiteWebAppRequest struct {
	ID         string `json:"id"`
	PayloadDir string `json:"payload_dir"`
	TargetRoot string `json:"target_root"`
}

// SiteWebAppResult reports the installed root.
type SiteWebAppResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Root   string `json:"root,omitempty"`
	Marker string `json:"marker,omitempty"`
}
