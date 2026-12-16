package main

import (
	"fmt"
	"runtime"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/internal/modules"
	"saopanel/internal/paths"
)

// buildRegistry assembles the module registry. Shared by serve and module list
// so the CLI can never drift from what the server actually registers.
func buildRegistry(started time.Time, deps modules.Deps) (*registry.Registry, error) {
	reg := registry.New()
	reg.SetBuildInfo(registry.BuildInfo{
		Version:   Version,
		Commit:    Commit,
		GoVersion: runtime.Version(),
		Started:   started,
	})
	if err := modules.Register(reg, deps); err != nil {
		return nil, err
	}
	return reg, nil
}

func runModuleCmd(args []string) error {
	if len(args) == 0 || args[0] != "list" {
		return fmt.Errorf("usage: saopanel module list")
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: saopanel module list")
	}

	reg, err := buildRegistry(time.Now(), modules.Deps{})
	if err != nil {
		return err
	}
	// One line per module, no header: the output is consumed by scripts and by
	// the module-count regression check.
	for _, m := range reg.Menus() {
		fmt.Printf("%s\t%s\n", m.Name, m.Title)
	}
	return nil
}

func usage() {
	fmt.Printf(`saopanel — lightweight AI server panel

usage:
  saopanel [flags]                  start the control plane
  saopanel serve [flags]            same as above (06 §3.6 unit spelling)
  saopanel healthcheck [flags]      probe /healthz, exit 0 when healthy
  saopanel url                      print the entrance and panel URLs
  saopanel entrance ensure          migrate a config to security.entrance.* and fill gaps
  saopanel module list              list registered modules (one per line)
  saopanel paths [--check]          print the layout tree (or verify it)
  saopanel auth reset-password --username <name>
                                    root-only takeover recovery: print a one-time
                                    temporary password and revoke sessions
  saopanel restore --from <file>    validate and restore a panel database backup
  saopanel backup remote status     show the configured remote backup target
  saopanel backup remote test       write/read/delete one probe object

flags:
  -version            print version and exit
  -root <dir>         installation root (default %s; -data is an alias)
  -config <file>      config file, wins over -data/-listen
  -listen <addr>      listen address (default 127.0.0.1:8080)
  -tiny               deprecated dev override: force low-memory profile
                      (normal switch: memory_profile in panel settings)
  -path <segment>     entrance path for this run (overrides security.entrance.path)

environment (wins over the config file, 06 §2):
  SAOPANEL_ROOT (alias: SAOPANEL_DATA), SAOPANEL_LISTEN, SAOPANEL_LOG_LEVEL,
  SAOPANEL_ENTRANCE_PATH, SAOPANEL_ENTRANCE_TTL, SAOPANEL_ENTRANCE=off,
  SAOPANEL_DOCKER_ENABLED, SAOPANEL_DOCKER_SOCKET, SAOPANEL_DOCKER_ALLOW_ALL,
  SAOPANEL_GOGC, SAOPANEL_GOMEMLIMIT
`, paths.DefaultRoot)
}
