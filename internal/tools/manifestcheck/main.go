// Command manifestcheck reads a directory of app manifests with the same loader
// the panel uses, and exits non-zero if any of them would be refused.
//
// It exists because a release is assembled in two repositories: saopanel-apps
// builds the tarballs and renders the manifest, saopanel packages it into
// /usr/share/saopanel/apps. Nothing in the apps repository can run this check —
// the loader lives here — so the check runs at the seam, in `make release`,
// before a manifest the panel cannot read is baked into a package.
//
// It also reports what the panel would *do* with each architecture, which is the
// question a rendered multi-arch manifest has to answer correctly: the size and
// the checksum the installer will use are per architecture, and getting them
// crossed is a release that installs on amd64 and fails its checksum on arm64.
package main

import (
	"fmt"
	"os"

	"saopanel/internal/appstore/manifest"
)

func main() {
	dir := "../saopanel-apps/dist/apps"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	list, err := manifest.LoadDir(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "manifestcheck: %v\n", err)
		os.Exit(1)
	}
	if len(list) == 0 {
		fmt.Fprintf(os.Stderr, "manifestcheck: %s holds no manifests\n", dir)
		os.Exit(1)
	}
	for _, m := range list {
		fmt.Printf("%s %s-%s (%s)\n", m.ID, m.Version, m.Build, dir)
		for _, arch := range []string{"amd64", "arm64"} {
			art, ok := m.ArtefactFor(arch)
			if !ok {
				fmt.Printf("  %-6s not in this release\n", arch)
				continue
			}
			if err := m.Compatible(arch); err != nil {
				fmt.Fprintf(os.Stderr, "manifestcheck: %s: %v\n", m.ID, err)
				os.Exit(1)
			}
			fmt.Printf("  %-6s %d bytes sha256=%s\n         from %s\n", arch, art.Size, art.SHA256, art.URL)
		}
	}
}
