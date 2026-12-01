package database

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

type serverBackupUser struct {
	UID int
	GID int
}

// serverBackupFS keeps the ownership operations injectable: the database
// module's tests run on Windows, where chown is unavailable, while production
// needs the real effective uid and account lookup.
type serverBackupFS struct {
	lookupUser func(string) (serverBackupUser, error)
	chown      func(string, int, int) error
	chmod      func(string, os.FileMode) error
	euid       func() int
}

func defaultServerBackupFS() serverBackupFS {
	return serverBackupFS{
		lookupUser: func(name string) (serverBackupUser, error) {
			u, err := user.Lookup(name)
			if err != nil {
				return serverBackupUser{}, err
			}
			uid, err := strconv.Atoi(u.Uid)
			if err != nil {
				return serverBackupUser{}, err
			}
			gid, err := strconv.Atoi(u.Gid)
			if err != nil {
				return serverBackupUser{}, err
			}
			return serverBackupUser{UID: uid, GID: gid}, nil
		},
		chown: os.Chown,
		chmod: os.Chmod,
		euid:  os.Geteuid,
	}
}

// handOffServerBackupDir makes one managed socket backup directory writable by
// the packaged service user without exposing the dump to anyone else. It runs
// after the job payload has chosen its identity, so adopted/readonly and TCP
// jobs keep their historical root/agent identity and never reach this path.
func (m *Module) handOffServerBackupDir(dir string, srv Server, run *protocol.DatabaseRun) error {
	if serverBackupRunAs(srv, run) != jobs.RunAsService {
		return nil
	}
	owner, err := m.backupFS.lookupUser(jobs.RunAsService)
	if err != nil {
		return serverBackupOwnerError("resolve "+jobs.RunAsService, err)
	}
	chain, err := serverBackupDirChain(m.deps.DataDir, dir)
	if err != nil {
		return serverBackupOwnerError("resolve the backup path", err)
	}
	euid := m.backupFS.euid()
	if euid != 0 {
		if euid != owner.UID {
			return coded(CodeBackupInvalid,
				"cannot hand the database backup directory to "+jobs.RunAsService+
					": the panel is not root and does not run as "+jobs.RunAsService)
		}
		return m.chmodServerBackupLeaf(dir)
	}
	for _, parent := range chain[:len(chain)-1] {
		if err := m.allowServerBackupTraverse(parent, owner); err != nil {
			return err
		}
	}
	if err := m.backupFS.chown(dir, owner.UID, owner.GID); err != nil {
		return serverBackupOwnerError("set the backup directory owner", err)
	}
	return m.chmodServerBackupLeaf(dir)
}

func (m *Module) chmodServerBackupLeaf(dir string) error {
	if err := m.backupFS.chmod(dir, 0o700); err != nil {
		return serverBackupOwnerError("secure the backup directory", err)
	}
	return nil
}

func (m *Module) allowServerBackupTraverse(path string, owner serverBackupUser) error {
	info, err := os.Lstat(path)
	if err != nil {
		return serverBackupOwnerError("inspect the backup path", err)
	}
	if !info.IsDir() {
		return coded(CodeBackupInvalid, "database backup path is not a directory")
	}
	uid, gid, haveOwner := serverBackupFileOwner(info)
	if haveOwner && serverBackupCanTraverse(info.Mode(), uid, gid, owner) {
		return nil
	}
	if !haveOwner && info.Mode().Perm()&0o001 != 0 {
		return nil
	}
	if err := m.backupFS.chown(path, -1, owner.GID); err != nil {
		return serverBackupOwnerError("set the backup path group", err)
	}
	if err := m.backupFS.chmod(path, serverBackupModeWithGroupExec(info.Mode())); err != nil {
		return serverBackupOwnerError("open the backup path", err)
	}
	return nil
}

func serverBackupCanTraverse(mode os.FileMode, uid, gid int, owner serverBackupUser) bool {
	perm := mode.Perm()
	if perm&0o001 != 0 {
		return true
	}
	if uid == owner.UID && perm&0o100 != 0 {
		return true
	}
	return gid == owner.GID && perm&0o010 != 0
}

func serverBackupModeWithGroupExec(mode os.FileMode) os.FileMode {
	return mode.Perm() | 0o010 | mode&(os.ModeSetgid|os.ModeSticky)
}

func serverBackupDirChain(root, dir string) ([]string, error) {
	root = filepath.Clean(root)
	dir = filepath.Clean(dir)
	if !within(root, dir) || root == dir {
		return nil, os.ErrInvalid
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, err
	}
	chain := []string{root}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		chain = append(chain, current)
	}
	return chain, nil
}

func serverBackupOwnerError(action string, err error) error {
	return coded(CodeBackupInvalid,
		"cannot prepare the database backup directory for "+jobs.RunAsService+": "+action+": "+err.Error())
}
