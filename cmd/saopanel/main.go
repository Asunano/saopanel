// Command saopanel is the control plane: HTTP/SSE API, web UI, AI
// orchestration, scheduling and audit.
//
// M0-4 scope: the node link from M0-3 plus the web skeleton — embedded SPA,
// session login, /api/modules and a dashboard driven by /api/nodes. Nothing
// here may bypass the registry (red line 4).
//
// This file is the CLI: dispatch, flags, precedence. serve.go assembles the
// running process, cli.go holds the subcommands and logging.go the runtime
// knobs (slog, idle GC).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"

	"saopanel/internal/config"
	"saopanel/internal/core/profile"
	"saopanel/internal/gate"
	"saopanel/internal/paneltls"
	"saopanel/internal/paths"
)

const defaultListen = "127.0.0.1:8080"

var (
	// defaultDataDir is the installation root: programs, packages, state, site
	// sources and logs live under it (docs/design/path-model.md).
	defaultDataDir = paths.DefaultRoot
	// defaultConfigPath is the layout's panel.yaml; the unit passes it anyway.
	defaultConfigPath = paths.PanelConfig()
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "saopanel: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return runCommand(args)
	}
	opts, err := parseFlags(args)
	if err != nil {
		return err
	}
	if opts.showVersion {
		fmt.Println(versionString())
		return nil
	}
	rt, err := resolve(opts)
	if err != nil {
		return err
	}
	return serve(rt)
}

func runCommand(args []string) error {
	switch args[0] {
	case "module":
		return runModuleCmd(args[1:])
	case "healthcheck":
		return runHealthcheck(args[1:])
	case "url":
		return runURL(args[1:])
	case "entrance":
		return runEntranceCmd(args[1:])
	case "job":
		return runJobCmd(args[1:])
	case "restore":
		return runRestoreCmd(args[1:])
	case "backup":
		return runBackupCmd(args[1:])
	case "cron":
		return runCronCmd(args[1:])
	case "paths":
		return runPathsCmd(args[1:])
	case "serve":
		// 06 §3.6 writes `saopanel serve --config ...` in the unit; the flag
		// set below is that same server. Accepting the word keeps the
		// documented unit and the binary in agreement.
		return run(args[1:])
	case "help":
		usage()
		return nil
	default:
		return fmt.Errorf("unknown command %q (try: saopanel help)", args[0])
	}
}

// cliOptions is exactly what the command line said, before the config file and
// the environment get a say.
type cliOptions struct {
	dataDir     string
	configPath  string
	listen      string
	path        string
	tiny        bool
	noAgent     bool
	showVersion bool
	dev         bool
	explicit    map[string]bool
}

func parseFlags(args []string) (cliOptions, error) {
	fs := flag.NewFlagSet("saopanel", flag.ContinueOnError)
	var o cliOptions
	fs.BoolVar(&o.showVersion, "version", false, "print version and exit")
	fs.StringVar(&o.dataDir, "root", defaultDataDir, "installation root (programs, state, sites, logs)")
	// -data is the pre-root name for the same thing. It stays as an alias so an
	// existing unit or script keeps working; -root wins when both are typed.
	fs.StringVar(&o.dataDir, "data", defaultDataDir, "alias of -root (deprecated)")
	fs.StringVar(&o.configPath, "config", defaultConfigPath, "config file; wins over -data/-listen")
	fs.StringVar(&o.listen, "listen", defaultListen, "listen address")
	fs.BoolVar(&o.tiny, "tiny", false, "low-memory profile (01 §1.2, 05 §M0-5)")
	fs.StringVar(&o.path, "path", "", "entrance path for this run (overrides security.entrance.path)")
	// Privileged work (install, unit files) belongs to the agent. This flag is
	// for a container, a test or a --no-agent install: without it an offline
	// agent is executor_unavailable, never a silent local install.
	fs.BoolVar(&o.noAgent, "no-agent", false, "no agent on this host: run jobs locally with rlimits")
	dev := registerDevFlags(fs)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.dev = dev != nil && *dev
	// Only a value the operator typed can conflict with the config file. The
	// flag defaults always differ from a config that sets the same key, and
	// warning about that on every boot trains people to ignore warnings.
	o.explicit = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { o.explicit[f.Name] = true })
	return o, nil
}

// boot is the resolved configuration: every precedence rule has been
// applied, the gate exists, and serve() may start using it.
type boot struct {
	opts     cliOptions
	cfg      config.Config
	prof     profile.Profile
	dataDir  string
	listen   string
	devMode  bool
	noAgent  bool
	entrance *gate.State
	panelTLS *paneltls.Service
	logger   *slog.Logger
}

// require2FAOnPublic is the effective policy. Dev mode has no authentication
// at all and always binds loopback, so it is deliberately not locked by this
// switch.
func (b *boot) require2FAOnPublic() bool {
	return !b.devMode && b.cfg.RequireTFAOnPublic() && publicListen(b.listen)
}

// resolve applies defaults < flags < config file < environment (06 §2), then
// builds the entrance gate. The gate defaults to enabled: a missing entrance
// path is not fatal, but it is fail-closed (the gate is on with no door, so
// everything but the exempt paths is 404) and gateState reports it. Running
// without a gate is explicit: install.sh --no-secret, enabled: false in the
// config, or SAOPANEL_ENTRANCE=off in the environment, which is what
// deploy/docker-compose.yml sets by default.
func resolve(opts cliOptions) (*boot, error) {
	prof := profile.Panel(opts.tiny)
	if err := prof.Apply(); err != nil {
		return nil, fmt.Errorf("memory profile: %w", err)
	}

	cfg, err := config.Load(opts.configPath)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", opts.configPath, err)
	}
	rt := &boot{opts: opts, cfg: cfg, prof: prof, noAgent: opts.noAgent, logger: newLogger(cfg.LogLevel)}
	slog.SetDefault(rt.logger)

	rt.dataDir = resolveDataDir(opts, cfg, rt.logger)
	// Everything the process derives from now on comes from one root.
	paths.SetRoot(rt.dataDir)
	rt.panelTLS = newPanelTLS(cfg)
	// A tree built by another layout is not something this binary can serve:
	// saying so at startup beats writing the new files into the old tree.
	if v, ok, err := paths.Default().OnDiskVersion(); err != nil {
		rt.logger.Warn("layout: cannot read .layout", "err", err)
	} else if ok && v != paths.LayoutVersion {
		return nil, fmt.Errorf("layout %d on disk, this binary speaks %d: reinstall instead of upgrading across layouts",
			v, paths.LayoutVersion)
	}
	rt.listen = resolveListen(opts, cfg, rt.logger)
	if p := strings.Trim(opts.path, "/"); p != "" {
		cfg.Security.Entrance.Path = p
	}
	if opts.dev {
		rt.devMode = true
		rt.listen = forceLoopback(rt.listen, rt.logger)
		rt.logger.Warn("dev mode: authentication and entrance gate disabled", "listen", rt.listen, "scope", "loopback only")
		off := false
		cfg.Security.Entrance.Enabled = &off
	}

	// A missing entrance path is not fatal: a manual or container start keeps
	// the gate on with no door rather than locking the operator out of the
	// config file. It is reported by the single startup line (gateState), not
	// by a second log site — "gate disabled" next to "gate=true" for the same
	// process is a lie either way.
	rt.entrance, err = gate.New(cfg)
	if err != nil && !errors.Is(err, gate.ErrNoPath) {
		return nil, fmt.Errorf("entrance: %w", err)
	}
	return rt, nil
}

// gateState renders the entrance as one field: on with the TTL, or off.
//
// The path itself never reaches the journal (06 §3.2.1), so a configured one
// prints as /*** and an unset one as (unset) — the second is a gate that is on
// but has no door, which is why only /healthz answers.
func (b *boot) gateState() string {
	if b.entrance == nil || !b.entrance.Enabled() {
		return "off"
	}
	ttl := int(b.entrance.TTL().Seconds())
	if b.entrance.Path() == "" {
		// No door: nothing but /healthz answers. Spelled out, because
		// "on path=(unset)" reads like the gate is merely unconfigured.
		return fmt.Sprintf("on path=unset (all 404 except /healthz) ttl=%d", ttl)
	}
	return fmt.Sprintf("on path=/*** ttl=%d", ttl)
}

func resolveDataDir(opts cliOptions, cfg config.Config, logger *slog.Logger) string {
	if cfg.DataDir == "" {
		return opts.dataDir
	}
	if (opts.explicit["root"] || opts.explicit["data"]) && cfg.DataDir != opts.dataDir {
		logger.Warn("config overrides -root", "flag", opts.dataDir, "config", cfg.DataDir)
	}
	return cfg.DataDir
}

// resolveListen: -listen flag, then the legacy listen key, then http.port.
// http.port exists so install.sh persists a random port without also
// persisting a bind address (06 §3.2.1).
func resolveListen(opts cliOptions, cfg config.Config, logger *slog.Logger) string {
	if cfg.Listen != "" {
		if opts.explicit["listen"] && cfg.Listen != opts.listen {
			logger.Warn("config overrides -listen", "flag", opts.listen, "config", cfg.Listen)
		}
		return cfg.Listen
	}
	if !opts.explicit["listen"] && cfg.HTTP.Port > 0 {
		return fmt.Sprintf(":%d", cfg.HTTP.Port)
	}
	return opts.listen
}

// forceLoopback keeps dev mode reachable only from this host: a dev build is
// never allowed to listen on a public interface, whatever -listen says.
func forceLoopback(addr string, logger *slog.Logger) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		logger.Warn("unparsable listen address, falling back to loopback", "addr", addr)
		return defaultListen
	}
	if host == "localhost" {
		return addr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return addr
	}
	logger.Warn("dev mode forces 127.0.0.1", "requested", addr)
	return net.JoinHostPort("127.0.0.1", port)
}
