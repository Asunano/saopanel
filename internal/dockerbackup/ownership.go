package dockerbackup

// Ownership of restored data. A bundle records the uid/gid of every bind, and
// the exporter wrote the owner of every volume entry into its tar header, so a
// restore can reproduce the ownership the exporter saw instead of leaving
// everything owned by root. The caller may override it for the whole restore
// (uid/gid) or for one bind/volume (bind_ownership / volume_ownership), in that
// order of precedence. Nothing here ever follows a symbolic link, and data of a
// skipped volume is never touched.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"saopanel/pkg/protocol"
)

// Ownership sources recorded in the restore answer.
const (
	ownershipFromManifest = "manifest"
	ownershipFromGlobal   = "global"
	ownershipFromBind     = "bind_ownership"
	ownershipFromVolume   = "volume_ownership"
)

// maxOwnershipID is the largest uid/gid a request may name (int32, the limit of
// every filesystem the panel supports).
const maxOwnershipID = 1<<31 - 1

// ownershipChoice is the ownership one restored bind or volume is given. A nil
// field keeps the bundle's own value, so an override may change only the owner
// or only the group. source names where a non-nil value came from.
type ownershipChoice struct {
	uid, gid *int
	source   string
}

// forced reports whether the caller asked for an ownership at all.
func (c ownershipChoice) forced() bool { return c.uid != nil || c.gid != nil }

// concrete resolves the fields the caller left empty from the bundle's value.
func (c ownershipChoice) concrete(uid, gid int) (int, int) {
	if c.uid != nil {
		uid = *c.uid
	}
	if c.gid != nil {
		gid = *c.gid
	}
	return uid, gid
}

// ownershipPlan is the resolved ownership of every bind and volume of a bundle.
type ownershipPlan struct {
	binds   map[string]ownershipChoice
	volumes map[string]ownershipChoice
}

func (p ownershipPlan) bind(bind protocol.DockerBackupBind) ownershipChoice {
	if choice, ok := p.binds[bind.Source]; ok {
		return choice
	}
	return ownershipChoice{source: ownershipFromManifest}
}

func (p ownershipPlan) volume(name string) ownershipChoice {
	if choice, ok := p.volumes[name]; ok {
		return choice
	}
	return ownershipChoice{source: ownershipFromManifest}
}

// planOwnership validates the request against the manifest and resolves one
// choice per target. A name the bundle does not carry is a caller mistake, not a
// silent no-op: it would hide a typo behind a restore that looked successful.
func planOwnership(manifest protocol.DockerBackupManifest,
	opt RestoreOptions) (ownershipPlan, error) {
	bindNames := make([]string, 0, len(manifest.Binds))
	for _, bind := range manifest.Binds {
		bindNames = append(bindNames, bind.Source)
	}
	volumeNames := make([]string, 0, len(manifest.Volumes))
	for _, volume := range manifest.Volumes {
		volumeNames = append(volumeNames, volume.Name)
	}
	if err := checkOwnerNames(opt.BindOwnership, bindNames, "bind_ownership"); err != nil {
		return ownershipPlan{}, err
	}
	if err := checkOwnerNames(opt.VolumeOwnership, volumeNames, "volume_ownership"); err != nil {
		return ownershipPlan{}, err
	}
	global := ownershipChoice{uid: opt.UID, gid: opt.GID, source: ownershipFromGlobal}
	plan := ownershipPlan{binds: map[string]ownershipChoice{},
		volumes: map[string]ownershipChoice{}}
	for _, bind := range manifest.Binds {
		plan.binds[bind.Source] = resolveChoice(bind.Source, opt.BindOwnership,
			global, ownershipFromBind)
	}
	for _, volume := range manifest.Volumes {
		plan.volumes[volume.Name] = resolveChoice(volume.Name, opt.VolumeOwnership,
			global, ownershipFromVolume)
	}
	return plan, nil
}

// resolveChoice applies the global pair and then the target's own entry.
func resolveChoice(name string, list []protocol.DockerBackupPathOwnership,
	global ownershipChoice, source string) ownershipChoice {
	choice := ownershipChoice{source: ownershipFromManifest}
	if global.forced() {
		choice = ownershipChoice{uid: global.uid, gid: global.gid, source: ownershipFromGlobal}
	}
	for i := range list {
		if !sameOwnerName(list[i].Name, name) {
			continue
		}
		merged := ownershipChoice{uid: list[i].UID, gid: list[i].GID, source: source}
		if merged.uid == nil {
			merged.uid = choice.uid
		}
		if merged.gid == nil {
			merged.gid = choice.gid
		}
		choice = merged
	}
	return choice
}

// sameOwnerName accepts the manifest spelling and its cleaned relative form, so
// "./data" and "data" name the same bind.
func sameOwnerName(left, right string) bool {
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	if left == right {
		return true
	}
	leftRel, leftOK := cleanBindRel(left)
	rightRel, rightOK := cleanBindRel(right)
	return leftOK && rightOK && leftRel == rightRel
}

func checkOwnerNames(list []protocol.DockerBackupPathOwnership, valid []string,
	field string) error {
	for _, entry := range list {
		if !stringIn(entry.Name, valid) {
			return invalid(field + " 的 name 不在备份中：" + entry.Name +
				"；可选值：" + strings.Join(valid, "，"))
		}
		if !validOwnershipID(entry.UID) || !validOwnershipID(entry.GID) {
			return invalid(field + " 的 uid/gid 必须在 0-2147483647 之间：" +
				entry.Name)
		}
	}
	return nil
}

func stringIn(raw string, valid []string) bool {
	for _, candidate := range valid {
		if sameOwnerName(raw, candidate) {
			return true
		}
	}
	return false
}

func validOwnershipID(value *int) bool {
	return value == nil || (*value >= 0 && *value <= maxOwnershipID)
}

// errOwnershipDenied reports that this process may not change ownership. It is a
// warning for a restore, never a failure: the bytes and modes are still right.
var errOwnershipDenied = errors.New("需要 root 权限才能恢复属主")

// chownTo sets the owner of one path without following a link. It reports
// whether it changed anything: an entry that already has the wanted owner is
// left alone, so a restore of root-owned data issues no syscall.
func chownTo(path string, uid, gid int) (bool, error) {
	if uid == os.Geteuid() && gid == os.Getegid() {
		return false, nil
	}
	if err := os.Lchown(path, uid, gid); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			return false, errOwnershipDenied
		}
		return false, err
	}
	return true, nil
}

// chownTree sets the owner of every entry at or below roots (the roots
// included). It counts what it changed and what it could not.
func chownTree(roots []string, uid, gid int) (changed, skipped int, err error) {
	for _, root := range roots {
		walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry,
			walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			currentUID, currentGID := fileUIDGID(info)
			if currentUID == uid && currentGID == gid {
				return nil
			}
			done, chownErr := chownTo(path, uid, gid)
			switch {
			case errors.Is(chownErr, errOwnershipDenied):
				skipped++
			case chownErr != nil:
				return chownErr
			case done:
				changed++
			}
			return nil
		})
		if walkErr != nil {
			return changed, skipped, coded(walkErr, "设置属主失败")
		}
	}
	return changed, skipped, nil
}
