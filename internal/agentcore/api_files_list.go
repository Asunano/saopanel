package agentcore

// List paging and the hidden-file flag. The handlers stay in api_files.go; the
// arithmetic lives here so the 400-line budget of that file survives the
// Explorer's extra columns.

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"

	"saopanel/pkg/agentapi"
)

// fileListScanMax bounds one directory read. A tree with more entries than this
// (a spool or a container overlay) reports has_more instead of materialising a
// million dirents; the client pages with offset.
const fileListScanMax = 20_000

// fileListChunk is the ReadDir unit inside the scan bound.
const fileListChunk = 512

// fileListHidden reports the Explorer's hidden-file toggle.
func fileListHidden(r *http.Request) bool {
	v := r.URL.Query().Get("hidden")
	return v == "1" || v == "true" || v == "yes"
}

// fileListOffset is the page start; negative and invalid values mean zero.
func fileListOffset(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// readFileListDir reads at most max entries. truncated is true when the
// directory held more, which the caller turns into has_more. A paged request
// asks for offset+limit+1 so the page can be sliced without holding the whole
// directory; fileListScanMax keeps that memory bound.
func readFileListDir(f *os.File, max int) ([]fs.DirEntry, bool, error) {
	if max > fileListScanMax {
		max = fileListScanMax
	}
	out := make([]fs.DirEntry, 0, fileListChunk)
	for len(out) < max {
		chunk, err := f.ReadDir(fileListChunk)
		out = append(out, chunk...)
		if err == io.EOF {
			return out, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
	return out, true, nil
}

// fileListPage slices the sorted entries. A truncated scan keeps has_more true
// even when the requested page fits, because the client has not seen the end.
func fileListPage(items []agentapi.FileEntry, offset, limit int) ([]agentapi.FileEntry, bool) {
	if offset >= len(items) {
		return []agentapi.FileEntry{}, false
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end], end < len(items)
}
