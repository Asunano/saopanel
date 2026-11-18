package main

import (
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"strconv"
	"strings"

	"crypto/rand"

	"saopanel/internal/config"
	"saopanel/internal/gate"
)

// The random port window (06 §3.2.1): below Linux's ephemeral range
// (32768+), high enough to stay out of the way of the usual 80/443/8080.
const (
	portLow   = 20000
	portHigh  = 31999
	portTries = 3
)

// pickPort returns a port nothing is listening on. The check is a real bind
// rather than a parse of `ss` output: the kernel is the authority on whether a
// port is free, and this way the script works on a box without iproute2.
func pickPort() (int, error) {
	for i := 0; i < portTries; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(portHigh-portLow+1)))
		if err != nil {
			return 0, err
		}
		p := portLow + int(n.Int64())
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err != nil {
			continue // in use (or not bindable); draw again
		}
		ln.Close()
		return p, nil
	}
	return 0, fmt.Errorf("could not find a free port in %d-%d after %d tries; pick one with --port", portLow, portHigh, portTries)
}

// portFromListen extracts the port from ":28471" or "0.0.0.0:28471".
func portFromListen(addr string) int {
	if addr == "" {
		return 0
	}
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// runURL prints the two addresses of 06 §3.2.1: the one-time entrance and the
// panel behind it. It reads the config instead of generating anything, so an
// operator can recover the entrance after an upgrade without reinstalling.
func runURL(args []string) error {
	fs := flag.NewFlagSet("url", flag.ContinueOnError)
	configFlag := fs.String("config", defaultConfigPath, "config file")
	hostFlag := fs.String("host", "", "host or IP to print (default: this machine's outbound IP)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configFlag)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configFlag, err)
	}
	host := strings.TrimSpace(*hostFlag)
	if host == "" {
		host = localIP()
	}
	port := cfg.HTTP.Port
	if port == 0 {
		port = portFromListen(cfg.Listen)
	}
	if port == 0 {
		return fmt.Errorf("no port configured in %s (http.port or listen)", *configFlag)
	}

	base := fmt.Sprintf("http://%s:%d", host, port)
	enabled := cfg.Security.Entrance.Enabled == nil || *cfg.Security.Entrance.Enabled
	path := strings.Trim(cfg.Security.Entrance.Path, "/")
	if enabled && path != "" {
		fmt.Printf("entrance : %s/%s\n", base, path)
		fmt.Printf("panel    : %s/\n", base)
		fmt.Println("\nthe entrance works once: log in there and the panel continues at /")
		return nil
	}
	fmt.Printf("panel    : %s/\n", base)
	fmt.Println("entrance : disabled (no security.entrance.path, or enabled is false)")
	return nil
}

// entranceOpts is the `entrance ensure` command line.
type entranceOpts struct {
	config  string
	path    string
	ttl     string
	enabled string
	port    int
	dryRun  bool
}

// runEntranceCmd implements `saopanel entrance ensure`, the upgrade path for a
// config written before the entrance existed or before the keys moved to
// security.entrance.*. It only fills in missing keys: an existing path and port
// are never replaced, which is what makes a reinstall keep the same entrance
// (06 §3.3 step 7).
func runEntranceCmd(args []string) error {
	if len(args) == 0 || args[0] != "ensure" {
		return fmt.Errorf("usage: saopanel entrance ensure -config <file> [--path P] [--port N] [--ttl 24h] [--enabled true|false]")
	}
	o, err := parseEntranceFlags(args[1:])
	if err != nil {
		return err
	}
	if _, err := os.Stat(o.config); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("config %s does not exist: write the base config first", o.config)
		}
		return err
	}
	cfg, err := config.Load(o.config)
	if err != nil {
		return fmt.Errorf("config %s: %w", o.config, err)
	}
	v, err := resolveEntranceValues(cfg, o)
	if err != nil {
		return err
	}

	// Only write when something actually changes. A reinstall of the same
	// version must leave config.yaml byte-identical: rewriting it on every run
	// would churn the mtime, reorder keys and (worse) make "the config did not
	// change" impossible to assert in the acceptance test.
	if !o.dryRun && entranceChanged(cfg, v) {
		if err := config.SaveEntrance(o.config, config.EntranceUpdate{
			Path: v.path, Port: v.port, Epoch: v.epoch, Enabled: v.enabled, TTL: v.ttl,
		}); err != nil {
			return fmt.Errorf("write %s: %w", o.config, err)
		}
	}
	// key=value lines: the installer parses this with sed, no JSON parser on a
	// minimal box.
	fmt.Printf("path=%s\nport=%d\nepoch=%d\nttl=%s\n", v.path, v.port, v.epoch, v.ttl)
	return nil
}

func parseEntranceFlags(args []string) (entranceOpts, error) {
	o := entranceOpts{}
	fs := flag.NewFlagSet("entrance ensure", flag.ContinueOnError)
	fs.StringVar(&o.config, "config", defaultConfigPath, "config file")
	fs.StringVar(&o.path, "path", "", "entrance path to use when the config has none")
	fs.IntVar(&o.port, "port", 0, "port to use when the config has none")
	fs.StringVar(&o.ttl, "ttl", "", "gate lifetime to use when the config has none")
	fs.StringVar(&o.enabled, "enabled", "", "true|false: override security.entrance.enabled")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print the values without writing the config")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.port != 0 && (o.port < 1 || o.port > 65535) {
		return o, fmt.Errorf("invalid --port %d", o.port)
	}
	return o, nil
}

// entranceValues is the resolved set that gets written and printed.
type entranceValues struct {
	path    string
	port    int
	epoch   int
	ttl     string
	enabled bool
}

func resolveEntranceValues(cfg config.Config, o entranceOpts) (entranceValues, error) {
	var v entranceValues
	var err error
	if v.path, err = entrancePath(cfg, o.path); err != nil {
		return v, err
	}
	if v.port, err = entrancePort(cfg, o.port); err != nil {
		return v, err
	}
	if v.ttl, err = entranceTTL(cfg, o.ttl); err != nil {
		return v, err
	}
	if v.enabled, err = entranceEnabled(cfg, o.enabled); err != nil {
		return v, err
	}
	v.epoch = cfg.Security.Entrance.PathEpoch
	if v.epoch < 1 {
		v.epoch = 1
	}
	return v, nil
}

func entrancePath(cfg config.Config, flagPath string) (string, error) {
	if p := strings.Trim(flagPath, "/"); p != "" {
		return p, nil
	}
	if p := strings.Trim(cfg.Security.Entrance.Path, "/"); p != "" {
		return p, nil
	}
	return gate.NewPath()
}

func entrancePort(cfg config.Config, flagPort int) (int, error) {
	if flagPort > 0 {
		return flagPort, nil
	}
	if cfg.HTTP.Port > 0 {
		return cfg.HTTP.Port, nil
	}
	if p := portFromListen(cfg.Listen); p > 0 {
		return p, nil
	}
	return pickPort()
}

func entranceTTL(cfg config.Config, flagTTL string) (string, error) {
	ttl := strings.TrimSpace(flagTTL)
	if ttl == "" {
		ttl = strings.TrimSpace(cfg.Security.Entrance.GateTTL)
	}
	if ttl == "" {
		return gate.FormatTTL(gate.DefaultTTL), nil
	}
	d, err := gate.ParseTTL(ttl)
	if err != nil {
		return "", err
	}
	return gate.FormatTTL(d), nil
}

func entranceEnabled(cfg config.Config, flagEnabled string) (bool, error) {
	enabled := true
	if cfg.Security.Entrance.Enabled != nil {
		enabled = *cfg.Security.Entrance.Enabled
	}
	switch strings.ToLower(strings.TrimSpace(flagEnabled)) {
	case "":
		return enabled, nil
	case "true", "on", "1", "yes":
		return true, nil
	case "false", "off", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid --enabled %q (true or false)", flagEnabled)
	}
}

func entranceChanged(cfg config.Config, v entranceValues) bool {
	sameEnabled := (cfg.Security.Entrance.Enabled == nil && v.enabled) ||
		(cfg.Security.Entrance.Enabled != nil && *cfg.Security.Entrance.Enabled == v.enabled)
	curTTL, _ := gate.ParseTTL(cfg.Security.Entrance.GateTTL)
	wantTTL, _ := gate.ParseTTL(v.ttl)
	return cfg.Security.Entrance.Path != v.path || cfg.HTTP.Port != v.port ||
		cfg.Security.Entrance.PathEpoch != v.epoch || !sameEnabled || curTTL != wantTTL ||
		cfg.HasLegacyEntrance()
}

// localIP is the address a remote peer would see, found without sending a
// packet (a UDP connect only sets the route).
func localIP() string {
	c, err := net.Dial("udp", "1.1.1.1:53")
	if err == nil {
		defer c.Close()
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP != nil {
			return a.IP.String()
		}
	}
	return "127.0.0.1"
}
