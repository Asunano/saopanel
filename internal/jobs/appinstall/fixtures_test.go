package appinstall

// Fixtures shared by the tests in this package.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"

	"saopanel/internal/appstore/manifest"
)

// appAt is a manifest for one version, with a removal plan this deployment
// accepts. The version matters here: a cancel has to tell "the attempt" from
// "what was already installed".
func appAt(h *harness, version string) manifest.Manifest {
	m := app(tarballAt(version), "https://example.invalid/"+version+".tar.gz")
	m.Version = version
	m.Build = "sao-r1"
	m.Uninstall.Remove = []string{h.versionDir(m), h.inst.UnitPath(unitName(m))}
	return m
}

// tarballAt is a tarball whose binary differs per version, so two versions are
// two distinct trees on disk.
func tarballAt(version string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	body := "#!/bin/sh\necho " + version + "\n"
	_ = tw.WriteHeader(&tar.Header{Name: "sbin/nginx", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}
