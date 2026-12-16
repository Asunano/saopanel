package dockerbackup

// Test helpers that build and mutate raw bundles. The positive path uses the
// real exporter (export_test.go); these helpers exist to produce the archives
// a malicious or broken uploader would send.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

type testEntry struct {
	Name string
	Body []byte
	Mode int64
	Type byte
	Link string
}

func unpackBundle(t *testing.T, path string) []testEntry {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	var out []testEntry
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		out = append(out, testEntry{Name: header.Name, Body: body,
			Mode: header.Mode, Type: header.Typeflag, Link: header.Linkname})
	}
	return out
}

func packBundle(t *testing.T, entries []testEntry) string {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		kind := entry.Type
		if kind == 0 {
			kind = tar.TypeReg
		}
		header := &tar.Header{
			Name: entry.Name, Mode: entry.Mode, Size: int64(len(entry.Body)),
			Typeflag: kind, Linkname: entry.Link, Format: tar.FormatPAX,
		}
		if kind == tar.TypeDir {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg || kind == tar.TypeRegA {
			if _, err := tw.Write(entry.Body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// exportedBundle runs the real exporter over the export fixture and returns
// the archive path plus its manifest.
func exportedBundle(t *testing.T) (string, *fakeDocker) {
	t.Helper()
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	return result.Archive, docker
}

// mutateEntries returns a pack function that edits the manifest or the entry
// list of a real bundle.
func mutateEntries(t *testing.T, path string, mutate func([]testEntry) []testEntry) string {
	t.Helper()
	entries := unpackBundle(t, path)
	return packBundle(t, mutate(entries))
}

func findEntry(entries []testEntry, name string) int {
	for i, entry := range entries {
		if entry.Name == name {
			return i
		}
	}
	return -1
}

func sortedNames(entries []testEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Name)
	}
	sort.Strings(out)
	return out
}
