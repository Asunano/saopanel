package manifest

// The removal list is the only part of a manifest that deletes something, so it
// is validated on load and again by the installer against the real apps root.
// Kept apart from the rest of the manifest for that reason: it is the one place
// where a mistake is not a broken install but lost data.

import (
	"fmt"
	"path"
	"strings"
)

// ValidateUninstallPlan checks the shape of the removal list. It cannot know
// whether a path is under this deployment's apps root (the installer does, and
// checks that separately), but it can refuse a list that is empty, relative or
// tries to climb out with "..".
func (m Manifest) ValidateUninstallPlan() error {
	if len(m.Uninstall.Remove) == 0 && !m.IsDocker() {
		return fmt.Errorf("uninstall.remove is empty: an uninstall that removes nothing is a lie")
	}
	for _, p := range m.Uninstall.Remove {
		if err := validateUninstallPath(p); err != nil {
			return err
		}
	}
	return nil
}

// validateUninstallPath accepts three shapes:
//
//   - {prefix} or a path below it, resolved to this app's version directory;
//   - a path relative to this app's root, resolved by the installer;
//   - an absolute path, for the unit the installer already checks by exact
//     name and for manifests written before the placeholder existed.
//
// The manifest package can reject shape and escape attempts here. The
// installer still checks that the resolved path is this app's tree or unit.
func validateUninstallPath(p string) error {
	if strings.ContainsAny(p, "\x00\r\n") {
		return fmt.Errorf("uninstall.remove %q contains a control character", p)
	}
	if p == PrefixPlaceholder || strings.HasPrefix(p, PrefixPlaceholder+"/") {
		rest := strings.TrimPrefix(strings.TrimPrefix(p, PrefixPlaceholder), "/")
		if rest == "" {
			return nil
		}
		return validateCleanRelative(rest, p)
	}
	if path.IsAbs(p) {
		clean := path.Clean(p)
		if clean != p {
			return fmt.Errorf("uninstall.remove %q is not clean (%s)", p, clean)
		}
		if tooBroad(clean) {
			return fmt.Errorf("uninstall.remove %q is too broad", p)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".." {
				return fmt.Errorf("uninstall.remove %q climbs out with ..", p)
			}
		}
		return nil
	}
	return validateCleanRelative(p, p)
}

// tooBroad refuses a removal that names a tree rather than something in one.
// Three components is the floor: /opt/saopanel/www is a tree to keep, and
// /var/www (two components) is exactly the kind of entry a package must not be
// able to delete.
func tooBroad(clean string) bool {
	if clean == "/" {
		return true
	}
	return len(strings.Split(strings.Trim(clean, "/"), "/")) < 3
}

func validateCleanRelative(p, original string) error {
	if p == "" {
		return fmt.Errorf("uninstall.remove %q is empty", original)
	}
	clean := path.Clean(p)
	if clean != p {
		return fmt.Errorf("uninstall.remove %q is not clean (%s)", original, clean)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("uninstall.remove %q climbs out with ..", original)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return fmt.Errorf("uninstall.remove %q climbs out with ..", original)
		}
	}
	return nil
}
