package agentcore

// P2b-4: archive creation and extraction, built or unpacked in <root>/state/work
// and crossing the user boundary only through pipeline OpWrite / OpRestore.
// archive.Extract refuses absolute entries, "..", symlinks, hardlinks and device
// nodes before writing; the staged top level is then moved into the target.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/archive"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFilesCompress = "/v1/files/compress"
	apiPathFilesExtract  = "/v1/files/extract"

	// The approval tool ids the BFF signs and the agent compares verbatim.
	apiToolFilesCompress = "files.compress"
	apiToolFilesExtract  = "files.extract"

	// maxCompressPaths bounds one request's argument count; the archive package
	// owns the entry and byte quotas.
	maxCompressPaths = 1000
)

// writeToolMethod is P2b-2's route -> method table; both routes are POST.
func init() {
	writeToolMethod[apiToolFilesCompress] = http.MethodPost
	writeToolMethod[apiToolFilesExtract] = http.MethodPost
}

type apiFileCompressRequest struct {
	Paths  []string `json:"paths"`
	Dest   string   `json:"dest"`
	Format string   `json:"format,omitempty"`
}

type apiFileExtractRequest struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

type apiFileCompressResult struct {
	Path       string        `json:"path"`
	Format     string        `json:"format"`
	Stats      archive.Stats `json:"stats"`
	Bytes      int64         `json:"bytes"`
	SHA256     string        `json:"sha256"`
	SnapshotID string        `json:"snapshot_id"`
}

type apiFileExtractResult struct {
	Dest       string        `json:"dest"`
	Format     string        `json:"format"`
	Stats      archive.Stats `json:"stats"`
	SnapshotID string        `json:"snapshot_id"`
}

// archiveWorkDir is panel-owned scratch derived from the policy's root.
func (s *APIServer) archiveWorkDir() string {
	return paths.Under(s.agent.opts.Root).Work()
}

// handleFileCompress answers POST /v1/files/compress, building in scratch
// first so a failure leaves no partial destination.
func (s *APIServer) handleFileCompress(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileCompressRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > maxCompressPaths {
		writeAPIFieldError(w, rid, "paths",
			fmt.Sprintf("paths must contain 1-%d items", maxCompressPaths))
		return
	}
	dest, format, sources, ok := s.prepareCompress(w, rid, &req)
	if !ok {
		return
	}
	tmp, cleanup, err := archive.TempFile(s.archiveWorkDir())
	if err != nil {
		writeArchiveInternal(w, rid)
		return
	}
	defer cleanup()
	defer tmp.Close()
	stats, err := archive.Compress(r.Context(), tmp, format, sources)
	if err != nil {
		writeArchiveError(w, rid, err, false)
		return
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		writeArchiveInternal(w, rid)
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.compress", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{
			Kind: pipeline.OpWrite, Path: dest, Reader: tmp, Mode: 0o644,
		}, dest)},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: apiFileCompressResult{
			Path: dest, Format: string(format), Stats: stats,
			Bytes: res.Bytes, SHA256: res.SHA256, SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// prepareCompress applies the destination policy and resolves format/sources.
func (s *APIServer) prepareCompress(w http.ResponseWriter, rid string,
	req *apiFileCompressRequest) (string, archive.Format, []archive.Source, bool) {
	if !checkBodyAbsPath(w, rid, "dest", req.Dest) {
		return "", "", nil, false
	}
	dest := s.pol.DecideCreate(req.Dest, policy.ModeWrite)
	if !dest.Allowed {
		writePolicyDenied(w, rid, dest.Reason)
		return "", "", nil, false
	}
	format, ok := parseArchiveFormat(w, rid, req.Format, dest.Path)
	if !ok {
		return "", "", nil, false
	}
	sources, ok := s.compressSources(w, rid, req.Paths, dest.Path)
	if !ok {
		return "", "", nil, false
	}
	return dest.Path, format, sources, true
}

// parseArchiveFormat honors an explicit format, else infers it from dest.
func parseArchiveFormat(w http.ResponseWriter, rid, raw, dest string) (archive.Format, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		format, err := archive.Detect(dest)
		if err != nil {
			writeAPIFieldError(w, rid, "dest", "dest must end in .zip, .tar.gz or .tgz")
			return "", false
		}
		return format, true
	case "zip":
		return archive.FormatZip, true
	case "tar.gz", "tgz":
		return archive.FormatTarGz, true
	default:
		writeAPIFieldError(w, rid, "format", "format must be zip, tar.gz or tgz")
		return "", false
	}
}

// compressSources resolves every selection: policy read, existence, no leaf
// symlink, unique name, no destination inside it, not the work directory.
func (s *APIServer) compressSources(w http.ResponseWriter, rid string,
	raw []string, dest string) ([]archive.Source, bool) {
	seen := make(map[string]bool, len(raw))
	sources := make([]archive.Source, 0, len(raw))
	work := s.archiveWorkDir()
	for i, input := range raw {
		field := fmt.Sprintf("paths[%d]", i)
		if !checkBodyAbsPath(w, rid, field, input) {
			return nil, false
		}
		d := s.pol.Decide(input, policy.ModeRead)
		if !d.Allowed {
			writePolicyDenied(w, rid, d.Reason)
			return nil, false
		}
		// Lstat the logical leaf rather than d.Path: policy resolves a read
		// symlink to its target, and a link must be refused as a source.
		info, err := os.Lstat(filepath.Clean(input))
		if err != nil {
			writeFileOpError(w, err, rid)
			return nil, false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			writeAPIFieldError(w, rid, field, "symlinks cannot be archived")
			return nil, false
		}
		if policy.WithinRoot(dest, d.Path) {
			writeAPIFieldError(w, rid, "dest", "dest must not live inside a source")
			return nil, false
		}
		if policy.WithinRoot(d.Path, work) {
			writeAPIFieldError(w, rid, field, "the panel work directory cannot be archived")
			return nil, false
		}
		name := filepath.Base(d.Path)
		if name == "." || name == string(filepath.Separator) || seen[name] {
			writeAPIFieldError(w, rid, field, "sources must have distinct names")
			return nil, false
		}
		seen[name] = true
		sources = append(sources, archive.Source{Path: d.Path, Name: name})
	}
	return sources, true
}

// handleFileExtract answers POST /v1/files/extract. The archive is unpacked
// into staging, then its top level moves into the target through OpRestore.
func (s *APIServer) handleFileExtract(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileExtractRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	format, size, f, ok := s.openExtractSource(w, rid, &req)
	if !ok {
		return
	}
	defer f.Close()
	dest, ok := s.prepareExtractDest(w, rid, req.Dest)
	if !ok {
		return
	}
	staging, cleanup, err := archive.TempDir(s.archiveWorkDir())
	if err != nil {
		writeArchiveInternal(w, rid)
		return
	}
	defer cleanup()
	stats, err := archive.Extract(r.Context(), f, size, format, staging)
	if err != nil {
		writeArchiveError(w, rid, err, true)
		return
	}
	ops, ok := s.extractOps(w, rid, staging, dest)
	if !ok {
		return
	}
	snapshotID := ""
	if len(ops) > 0 {
		res, err := s.pipe.Run(r.Context(), pipeline.Request{
			Tool: "files.extract", Actor: apiLocalAdminActor, Ops: ops,
		})
		if err != nil {
			writeFileOpError(w, err, rid)
			return
		}
		snapshotID = res.SnapshotID
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: apiFileExtractResult{
			Dest: dest, Format: string(format), Stats: stats, SnapshotID: snapshotID,
		},
		RequestID: rid,
	})
}

// openExtractSource validates policy/regular/format for the archive argument.
func (s *APIServer) openExtractSource(w http.ResponseWriter, rid string,
	req *apiFileExtractRequest) (archive.Format, int64, *os.File, bool) {
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return "", 0, nil, false
	}
	src := s.pol.Decide(req.Path, policy.ModeRead)
	if !src.Allowed {
		writePolicyDenied(w, rid, src.Reason)
		return "", 0, nil, false
	}
	if _, err := os.Lstat(src.Path); err != nil {
		writeFileOpError(w, err, rid)
		return "", 0, nil, false
	}
	format, err := archive.Detect(src.Path)
	if err != nil {
		writeAPIFieldError(w, rid, "path", "path must end in .zip, .tar.gz or .tgz")
		return "", 0, nil, false
	}
	f, err := s.pol.Open(src.Path, policy.ModeRead)
	if err != nil {
		writeFileOpError(w, err, rid)
		return "", 0, nil, false
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		writeArchiveInternal(w, rid)
		return "", 0, nil, false
	}
	if !info.Mode().IsRegular() {
		f.Close()
		writeAPIFieldError(w, rid, "path", "archive is not a regular file")
		return "", 0, nil, false
	}
	return format, info.Size(), f, true
}

// prepareExtractDest applies policy and accepts a missing target or a directory.
func (s *APIServer) prepareExtractDest(w http.ResponseWriter, rid, raw string) (string, bool) {
	if !checkBodyAbsPath(w, rid, "dest", raw) {
		return "", false
	}
	dest := s.pol.DecideCreate(raw, policy.ModeWrite)
	if !dest.Allowed {
		writePolicyDenied(w, rid, dest.Reason)
		return "", false
	}
	if !s.checkExtractDest(w, rid, dest.Path) {
		return "", false
	}
	return dest.Path, true
}

func (s *APIServer) checkExtractDest(w http.ResponseWriter, rid, dest string) bool {
	info, err := os.Lstat(dest)
	if err == nil {
		if !info.IsDir() {
			writeAPIFieldError(w, rid, "dest", "extract destination is not a directory")
			return false
		}
		return true
	}
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	writeFileOpError(w, err, rid)
	return false
}

// extractOps plans the user-side moves. A missing destination is created by the
// pipeline; an existing top-level name is a 409 because OpRestore never overwrites.
func (s *APIServer) extractOps(w http.ResponseWriter, rid, staging, dest string) ([]pipeline.Op, bool) {
	var ops []pipeline.Op
	if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
		ops = append(ops, inheritOwner(pipeline.Op{Kind: pipeline.OpMkdir, Path: dest, Mode: 0o755}, dest))
	} else if err != nil {
		writeFileOpError(w, err, rid)
		return nil, false
	}
	top, err := archive.TopLevel(staging)
	if err != nil {
		writeArchiveInternal(w, rid)
		return nil, false
	}
	for _, src := range top {
		target := filepath.Join(dest, filepath.Base(src))
		if _, err := os.Lstat(target); err == nil {
			writeAPIErrorDetails(w, http.StatusConflict, "extract_target_exists",
				"extract target already exists", rid, map[string]any{"dest": target})
			return nil, false
		} else if !errors.Is(err, fs.ErrNotExist) {
			writeFileOpError(w, err, rid)
			return nil, false
		}
		ops = append(ops, extractEntryOwner(
			pipeline.Op{Kind: pipeline.OpRestore, Path: src, Dest: target}, dest, target))
	}
	return ops, true
}

// writeArchiveError maps the archive package's errors. An unsupported container
// is an argument error; every extraction failure is extract_invalid (unsafe,
// corrupt or over quota); a compression failure is internal unless it is one of
// the package's stable argument/limit errors.
func writeArchiveError(w http.ResponseWriter, rid string, err error, extract bool) {
	if errors.Is(err, archive.ErrFormat) {
		writeAPIFieldError(w, rid, "path", "unsupported archive format")
		return
	}
	if extract {
		writeAPIError(w, http.StatusUnprocessableEntity, "extract_invalid",
			"archive is unsafe, corrupt or exceeds the extraction limits", rid)
		return
	}
	if !errors.Is(err, archive.ErrUnsafeEntry) && !errors.Is(err, archive.ErrLimit) {
		writeArchiveInternal(w, rid)
		return
	}
	writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid",
		"archive exceeds the compression limits", rid)
}

func writeArchiveInternal(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusInternalServerError, "internal",
		"archive operation failed", rid)
}
