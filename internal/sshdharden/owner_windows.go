//go:build windows

package sshdharden

import "os"

func ownedBy(os.FileInfo, User) (bool, string) { return true, "" }

func secureMode(os.FileInfo) bool { return true }
