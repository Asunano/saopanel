package agentapi

import "time"

// FileRoot is one browsable directory published by GET /v1/files/roots. The
// list is derived from the agent-side policy, never from the request.
//
// The allowlist roots keep Write=false. The full-root policy publishes "/"
// with Write=true, because the administrator file manager may write anywhere
// the process can; the field is a capability, not a promise about one node.
type FileRoot struct {
	Path  string `json:"path"`
	Zone  string `json:"zone"`
	Write bool   `json:"write"`
}

// FileRoots is the payload of GET /v1/files/roots.
type FileRoots struct {
	Roots []FileRoot `json:"roots"`
}

// FileEntry is one directory entry or a stat result. Name is the base name;
// Path is the absolute path the client can pass back to a read endpoint.
//
// Dir is a bool rather than a type enum because P2a only needs to choose a
// listing target: a symlink is not a directory here, and content reads reject
// anything that is not a regular file.
//
// ETag is the §7.5 content hash `"file:<sha256>"`, present on a file stat and
// omitted elsewhere: a directory has no content, a file over the 4 MiB read
// bound has no cheap hash, and a listing never hashes its entries. A client
// sends it back verbatim in If-Match for a write.
type FileEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Dir     bool      `json:"dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	Perm    string    `json:"perm"`
	ModTime time.Time `json:"mod_time"`
	ETag    string    `json:"etag,omitempty"`
	// UID/GID are the numeric owner of the inode. Zero is root, so the fields
	// are always serialized instead of using omitempty: an omitted owner would
	// read as "unknown" on exactly the files an administrator edits most.
	UID uint32 `json:"uid"`
	GID uint32 `json:"gid"`
	// Symlink marks a symbolic link. Dir follows the link target so an
	// Explorer can open it; LinkTarget is the raw readlink value.
	Symlink    bool   `json:"symlink,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	// Sensitive is a red marker, not a gate. Credential-looking paths and the
	// panel's own secret store set it; reads and writes remain allowed.
	Sensitive bool `json:"sensitive,omitempty"`
}

// FileList is the payload of GET /v1/files. Items is always an array (never
// null) and sorted by name; HasMore says the directory held more entries than
// the effective limit.
type FileList struct {
	Path  string      `json:"path"`
	Items []FileEntry `json:"items"`
	Limit int         `json:"limit"`
	// Offset/Total describe the page the client asked for. Total is the number
	// of entries the scan materialised (capped, see has_more), not a promise of
	// the directory's exact size.
	Offset  int  `json:"offset"`
	Total   int  `json:"total"`
	HasMore bool `json:"has_more"`
	// HiddenCount is how many dot entries the scan skipped because the client
	// asked for visible entries only. It lets the Explorer explain an otherwise
	// empty /root instead of claiming the directory itself is empty.
	HiddenCount int `json:"hidden_count,omitempty"`
}

// FileSearch is the payload of GET /v1/files/search. Items is always an array
// (never null) and sorted by path, so two agents cannot disagree about order.
//
// A hit is a base-name match on a file or a directory: a directory match is
// what lets a client drill down without a second listing. Truncated means the
// walk stopped at the effective limit, not that the tree ended there.
type FileSearch struct {
	Root      string      `json:"root"`
	Query     string      `json:"query"`
	Items     []FileEntry `json:"items"`
	Truncated bool        `json:"truncated"`
	Limit     int         `json:"limit"`
}

// FileProperties is the payload of GET /v1/files/properties: one stat plus the
// names and link information the Explorer's property sheet shows. It embeds
// FileEntry so a client can reuse the same row renderer.
type FileProperties struct {
	FileEntry
	Type       string `json:"type"`
	Owner      string `json:"owner,omitempty"`
	Group      string `json:"group,omitempty"`
	Readable   bool   `json:"readable"`
	Writable   bool   `json:"writable"`
	Executable bool   `json:"executable"`
}
