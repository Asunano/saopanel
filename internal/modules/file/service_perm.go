package file

// Permission and ownership edits. Both are pipeline operations so a mode or
// owner change is snapshotted and audited like a byte write; neither can reach
// a read-only grant because the pipeline's precheck calls policy with
// ModeWrite.

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"regexp"
	"strconv"
	"strings"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
)

// ownerName is deliberately narrow: a name reaches os/user lookup, never a
// shell. Dots and dashes are allowed after the first character so
// "www-data" and "systemd-network" work.
var ownerName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)

// parseMode accepts one to four octal digits (an optional leading 0 is
// ignored) in the range 0-7777 and maps the setuid/setgid/sticky bits to Go's
// FileMode, which is not the numeric Unix encoding.
func parseMode(raw string) (os.FileMode, uint32, error) {
	s := strings.TrimSpace(raw)
	if len(s) > 1 && s[0] == '0' {
		s = s[1:]
	}
	if s == "" || len(s) > 4 {
		return 0, 0, &toolError{code: "args_invalid", msg: "mode must be 1-4 octal digits (0-7777)"}
	}
	var v uint32
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, 0, &toolError{code: "args_invalid", msg: "mode is not octal"}
		}
		v = v*8 + uint32(c-'0')
	}
	if v > 0o7777 {
		return 0, 0, &toolError{code: "args_invalid", msg: "mode must be between 0 and 7777"}
	}
	mode := os.FileMode(v & 0o777)
	if v&0o4000 != 0 {
		mode |= os.ModeSetuid
	}
	if v&0o2000 != 0 {
		mode |= os.ModeSetgid
	}
	if v&0o1000 != 0 {
		mode |= os.ModeSticky
	}
	return mode, v, nil
}

func validateOwnerName(label, name string) error {
	if name == "" {
		return nil
	}
	if !ownerName.MatchString(name) {
		return &toolError{code: "args_invalid", msg: label + " contains characters that are not allowed"}
	}
	return nil
}

func lookupOwner(userName, groupName string) (int, int, error) {
	if err := validateOwnerName("user", userName); err != nil {
		return 0, 0, err
	}
	if err := validateOwnerName("group", groupName); err != nil {
		return 0, 0, err
	}
	uid, gid := -1, -1
	if userName != "" {
		u, err := user.Lookup(userName)
		if err != nil {
			return 0, 0, &toolError{code: "args_invalid", msg: fmt.Sprintf("unknown user %q", userName)}
		}
		if uid, err = strconv.Atoi(u.Uid); err != nil {
			return 0, 0, &toolError{code: "args_invalid", msg: "user has a non-numeric uid"}
		}
	}
	if groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			return 0, 0, &toolError{code: "args_invalid", msg: fmt.Sprintf("unknown group %q", groupName)}
		}
		if gid, err = strconv.Atoi(g.Gid); err != nil {
			return 0, 0, &toolError{code: "args_invalid", msg: "group has a non-numeric gid"}
		}
	}
	if uid < 0 && gid < 0 {
		return 0, 0, &toolError{code: "args_invalid", msg: "user or group is required"}
	}
	return uid, gid, nil
}

func (m *Module) chmod(ctx context.Context, a chmodArgs) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	mode, octal, err := parseMode(a.Mode)
	if err != nil {
		return nil, err
	}
	path, err := m.resolve(a.Path, policy.ModeWrite)
	if err != nil {
		return nil, err
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.chmod", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx),
		Ops: []pipeline.Op{{Kind: pipeline.OpChmod, Path: path, Mode: mode}},
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "mode": fmt.Sprintf("%04o", octal), "snapshot_id": res.SnapshotID}, nil
}

func (m *Module) chown(ctx context.Context, a chownArgs) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	uid, gid, err := lookupOwner(a.User, a.Group)
	if err != nil {
		return nil, err
	}
	path, err := m.resolve(a.Path, policy.ModeWrite)
	if err != nil {
		return nil, err
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.chown", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx),
		Ops: []pipeline.Op{{Kind: pipeline.OpChown, Path: path, UID: uid, GID: gid}},
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "uid": uid, "gid": gid, "snapshot_id": res.SnapshotID}, nil
}
