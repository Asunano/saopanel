//go:build !windows

package redis

import "saopanel/internal/paths"

func defaultDataDir() string { return paths.Root() }
