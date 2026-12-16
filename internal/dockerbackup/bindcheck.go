package dockerbackup

// Bind integrity. The exporter hashed a deterministic listing: each node's
// kind, archive name, mode, uid, gid and size in sorted order, with regular
// file bytes appended as they were read. It wrote the archive in that same
// order, so the reader rebuilds the same digest incrementally while it
// extracts: metadata first, then the entry's own bytes. No second pass and no
// ownership change on disk is needed.

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"

	"saopanel/pkg/protocol"
)

type bindCheck struct {
	Bind      protocol.DockerBackupBind
	hasher    hash.Hash
	nodes     int
	files     int
	totalSize int64
}

func newBindChecks(binds []protocol.DockerBackupBind) []*bindCheck {
	out := make([]*bindCheck, 0, len(binds))
	for _, bind := range binds {
		out = append(out, &bindCheck{Bind: bind, hasher: sha256.New()})
	}
	return out
}

// matchBind picks the manifest bind whose archive prefix owns entry name.
// The longest prefix wins, and the next character must be a separator.
func matchBind(checks []*bindCheck, name string) *bindCheck {
	trimmed := strings.TrimSuffix(name, "/")
	var best *bindCheck
	for _, check := range checks {
		archive := strings.TrimSuffix(check.Bind.Archive, "/")
		if trimmed != archive && !strings.HasPrefix(trimmed, archive+"/") {
			continue
		}
		if best == nil || len(check.Bind.Archive) > len(best.Bind.Archive) {
			best = check
		}
	}
	return best
}

// addDir appends one directory node. Its name keeps the trailing slash the
// exporter wrote, because the digest covers the exact archive name.
func (c *bindCheck) addDir(name string, header *tar.Header) {
	c.headerLine("d", name, header)
	c.nodes++
}

// beginFile writes the metadata line before the caller streams the bytes.
func (c *bindCheck) beginFile(name string, header *tar.Header) {
	c.headerLine("f", name, header)
}

// endFile records the counters of a file whose bytes already reached hasher.
func (c *bindCheck) endFile(size int64) {
	c.nodes++
	c.files++
	c.totalSize += size
}

func (c *bindCheck) headerLine(kind, name string, header *tar.Header) {
	fmt.Fprintf(c.hasher, "%s\x00%s\x00%o\x00%d\x00%d\x00%d\x00", kind, name,
		header.Mode&0o777, header.Uid, header.Gid, header.Size)
}

// verify compares the rebuilt digest with the manifest claim.
func (c *bindCheck) verify() error {
	if c.nodes == 0 {
		return invalid("清单声明了 bind " + c.Bind.Source + "，但归档中没有它的条目")
	}
	if got := hex.EncodeToString(c.hasher.Sum(nil)); got != c.Bind.SHA256 {
		return invalid("bind " + c.Bind.Source + " 的摘要与清单不符")
	}
	if c.totalSize != c.Bind.Bytes || c.files != c.Bind.Files {
		return invalid("bind " + c.Bind.Source + " 的文件统计与清单不符")
	}
	return nil
}

// bindRestoreRel is the project-relative directory a bind is restored to. The
// archive prefix is authoritative: it was validated when the manifest was
// accepted, and a source spelling cannot redirect it.
func bindRestoreRel(bind protocol.DockerBackupBind) (string, bool) {
	if bind.Archive == "binds" {
		return ".", true
	}
	rel, ok := strings.CutPrefix(bind.Archive, "binds/")
	if !ok {
		return "", false
	}
	return cleanBindRel(rel)
}
