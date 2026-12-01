package site

// The change history of a site, and the place a deleted site's configuration
// waits.
//
// S1 made the file on disk the source of truth: the row indexed it, and
// nothing else existed. S2 turns a save into a transaction, and a transaction
// that dies half way has to be visible afterwards. These types are that
// visible record.
//
// Two rules shape everything here:
//
//   - A version is immutable. A change that is rolled back becomes a NEW
//     version with the old bytes back, never a rewrite of the old row. "The
//     file as it was at version 3" therefore stays true forever.
//   - The version number only ever grows, per site. A restore allocates a new
//     number rather than reviving an old one, so an operator's "go back to
//     what I had on Tuesday" does not silently become "the version 3 I saw
//     last month".
//
// The sizes are the ones the design fixed and review confirmed: 20 versions
// per site, and 30 days in the trash.

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"
)

// Version status. The states a version can be in, and the only ones.
//
//	pending    - written, not yet proven by nginx
//	current    - the version the site is serving
//	superseded - was current, replaced by a newer version
//	rolled_back - the change failed and the old bytes are back
//	trashed    - the site was deleted; the bytes wait in the trash
//	missing    - the site's file was already gone when the row was written
//	failed     - the outcome could not be decided; a human has to look
const (
	StatusPending    = "pending"
	StatusCurrent    = "current"
	StatusSuperseded = "superseded"
	StatusRolledBack = "rolled_back"
	StatusTrashed    = "trashed"
	StatusMissing    = "missing"
	StatusFailed     = "failed"
)

// Limits the design fixed.
const (
	// MaxVersionsPerSite is how many versions one site keeps. The oldest
	// superseded ones go first; the current one never goes.
	MaxVersionsPerSite = 20
	// MaxTrashDays is how long a deleted site stays recoverable.
	MaxTrashDays = 30
	// MaxConfBytes is the largest rendered configuration a version may hold.
	MaxConfBytes = 64 << 10
)

// Version is one immutable snapshot of a site's rendered configuration.
//
// Conf is the whole file as it was written, not a diff against the previous
// version: a restore has to put back exactly the bytes that were there, and
// a diff against a base that may itself change cannot promise that.
type Version struct {
	SiteID          string
	Version         int
	Status          string
	Template        string
	TemplateVersion int
	Conf            string
	SHA256          string
	BaseVersion     int
	Actor           string
	Tool            string
	ApprovalID      string
	Note            string
	CreatedAt       time.Time
	CommittedAt     *time.Time
}

// VersionMeta is a version without its configuration.
//
// The list endpoint returns these: a site with 20 versions would otherwise
// carry 20 whole configuration files into a table that only shows names.
type VersionMeta struct {
	SiteID          string     `json:"site_id"`
	Version         int        `json:"version"`
	Status          string     `json:"status"`
	Template        string     `json:"template"`
	TemplateVersion int        `json:"template_version"`
	SHA256          string     `json:"sha256"`
	BaseVersion     int        `json:"base_version"`
	Actor           string     `json:"actor"`
	Tool            string     `json:"tool"`
	ApprovalID      string     `json:"approval_id,omitempty"`
	Note            string     `json:"note,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	CommittedAt     *time.Time `json:"committed_at,omitempty"`
}

// Meta drops the configuration and keeps what a list needs.
func (v Version) Meta() VersionMeta {
	return VersionMeta{
		SiteID:          v.SiteID,
		Version:         v.Version,
		Status:          v.Status,
		Template:        v.Template,
		TemplateVersion: v.TemplateVersion,
		SHA256:          v.SHA256,
		BaseVersion:     v.BaseVersion,
		Actor:           v.Actor,
		Tool:            v.Tool,
		ApprovalID:      v.ApprovalID,
		Note:            v.Note,
		CreatedAt:       v.CreatedAt,
		CommittedAt:     v.CommittedAt,
	}
}

// Trash is a deleted site: the row it had and the configuration it was
// serving, kept until it is restored or its 30 days are up.
//
// The web root is not in here on purpose. It was never the panel's to delete.
type Trash struct {
	ID       string
	SiteID   string
	SiteJSON string
	// BindingsJSON is the site/database association snapshot taken before the
	// site row was deleted. The restore path rebuilds the rows from it.
	BindingsJSON string
	Conf         string
	SHA256       string
	Version      int
	DeletedAt    time.Time
	ExpiresAt    time.Time
	RestoredAt   *time.Time
	Actor        string
	Tool         string
	ApprovalID   string
	Note         string
}

// TrashMeta is a trash entry without the row and the configuration.
type TrashMeta struct {
	ID         string     `json:"id"`
	SiteID     string     `json:"site_id"`
	Version    int        `json:"version"`
	SHA256     string     `json:"sha256"`
	DeletedAt  time.Time  `json:"deleted_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RestoredAt *time.Time `json:"restored_at,omitempty"`
	Actor      string     `json:"actor,omitempty"`
	Tool       string     `json:"tool,omitempty"`
}

// Meta drops the payload and keeps what a list needs.
func (t Trash) Meta() TrashMeta {
	return TrashMeta{
		ID:         t.ID,
		SiteID:     t.SiteID,
		Version:    t.Version,
		SHA256:     t.SHA256,
		DeletedAt:  t.DeletedAt,
		ExpiresAt:  t.ExpiresAt,
		RestoredAt: t.RestoredAt,
		Actor:      t.Actor,
		Tool:       t.Tool,
	}
}

// Restored reports whether the site came back out of the trash.
func (t Trash) Restored() bool { return t.RestoredAt != nil && !t.RestoredAt.IsZero() }

// Expired reports whether the entry is past its 30 days and still waiting.
//
// A restored entry is never expired: it was taken back out, and the row stays
// only as the record that it was taken back out.
func (t Trash) Expired(now time.Time) bool {
	return !t.Restored() && now.After(t.ExpiresAt)
}

// SHA256Hex is the digest a version row carries. It is the digest of the
// configuration bytes, so a reader can tell whether the file on disk is still
// the one the row describes.
func SHA256Hex(conf string) string {
	sum := sha256.Sum256([]byte(conf))
	return hex.EncodeToString(sum[:])
}

// EvictVersions returns the versions a site may drop to stay within keep.
//
// Only superseded versions are candidates. The current version is what the
// site is serving, and a pending one is a change in flight; neither may
// disappear under an operator who is looking at it. The oldest go first,
// because the newest superseded version is the one an operator is most
// likely to want back.
//
// The returned numbers are the ones to delete, oldest first.
func EvictVersions(versions []VersionMeta, keep int) []int {
	if keep <= 0 {
		keep = MaxVersionsPerSite
	}
	if len(versions) <= keep {
		return nil
	}
	superseded := make([]VersionMeta, 0, len(versions))
	for _, v := range versions {
		if v.Status == StatusSuperseded {
			superseded = append(superseded, v)
		}
	}
	sort.Slice(superseded, func(i, j int) bool {
		return superseded[i].Version < superseded[j].Version
	})
	need := len(versions) - keep
	if need > len(superseded) {
		need = len(superseded)
	}
	out := make([]int, 0, need)
	for _, v := range superseded[:need] {
		out = append(out, v.Version)
	}
	return out
}
