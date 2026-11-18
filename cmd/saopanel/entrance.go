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
	enabled := cfg.Security.Enabled == nil || *cfg.Security.Enabled
	path := strings.Trim(cfg.HTTP.Path, "/")
	if enabled && path != "" {
		fmt.Printf("entrance : %s/%s\n", base, path)
		fmt.Printf("panel    : %s/\n", base)
		fmt.Println("\nthe entrance works once: log in there and the panel continues at /")
		return nil
	}
	fmt.Printf("panel    : %s/\n", base)
	fmt.Println("entrance : disabled (no http.path, or security.enabled is false)")
	return nil
}

// runEntranceCmd implements `saopanel entrance ensure`, the upgrade path for a
// config written before the entrance existed. It only fills in missing keys:
// an existing path and port are never replaced, which is what makes a reinstall
// keep the same entrance (06 §3.3 step 7).
func runEntranceCmd(args []string) error {
	if len(args) == 0 || args[0] != "ensure" {
		return fmt.Errorf("usage: saopanel entrance ensure -config <file> [--path P] [--port N] [--ttl 24h] [--dry-run]")
	}
	fs := flag.NewFlagSet("entrance ensure", flag.ContinueOnError)
	configFlag := fs.String("config", defaultConfigPath, "config file")
	pathFlag := fs.String("path", "", "entrance path to use when the config has none")
	portFlag := fs.Int("port", 0, "port to use when the config has none")
	ttlFlag := fs.String("ttl", "", "gate lifetime to use when the config has none")
	enabledFlag := fs.String("enabled", "", "true|false: override security.enabled")
	dryRun := fs.Bool("dry-run", false, "print the values without writing the config")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *portFlag != 0 && (*portFlag < 1 || *portFlag > 65535) {
		return fmt.Errorf("invalid --port %d", *portFlag)
	}

	if _, err := os.Stat(*configFlag); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("config %s does not exist: write the base config first", *configFlag)
		}
		return err
	}
	cfg, err := config.Load(*configFlag)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configFlag, err)
	}

	path := strings.Trim(cfg.HTTP.Path, "/")
	if p := strings.Trim(*pathFlag, "/"); p != "" {
		path = p
	}
	if path == "" {
		if path, err = gate.NewPath(); err != nil {
			return err
		}
	}

	port := cfg.HTTP.Port
	if *portFlag > 0 {
		port = *portFlag
	}
	if port == 0 {
		if port = portFromListen(cfg.Listen); port == 0 {
			if port, err = pickPort(); err != nil {
				return err
			}
		}
	}

	ttl := strings.TrimSpace(cfg.Security.GateTTL)
	if *ttlFlag != "" {
		ttl = *ttlFlag
	}
	if _, err := gate.ParseTTL(ttl); err != nil {
		return err
	}
	if ttl == "" {
		ttl = gate.FormatTTL(gate.DefaultTTL)
	}

	enabled := true
	if cfg.Security.Enabled != nil {
		enabled = *cfg.Security.Enabled
	}
	switch strings.ToLower(strings.TrimSpace(*enabledFlag)) {
	case "":
	case "true", "on", "1", "yes":
		enabled = true
	case "false", "off", "0", "no":
		enabled = false
	default:
		return fmt.Errorf("invalid --enabled %q (true or false)", *enabledFlag)
	}
	epoch := cfg.Security.PathEpoch
	if epoch < 1 {
		epoch = 1
	}

	// Only write when something actually changes. A reinstall of the same
	// version must leave config.yaml byte-identical: rewriting it on every run
	// would churn the mtime, reorder keys and (worse) make "the config did not
	// change" impossible to assert in the acceptance test.
	sameEnabled := (cfg.Security.Enabled == nil && enabled) ||
		(cfg.Security.Enabled != nil && *cfg.Security.Enabled == enabled)
	ttlNormalized, _ := gate.ParseTTL(ttl)
	curTTL, _ := gate.ParseTTL(cfg.Security.GateTTL)
	needWrite := cfg.HTTP.Path != path || cfg.HTTP.Port != port ||
		cfg.Security.PathEpoch != epoch || !sameEnabled || curTTL != ttlNormalized
	if !*dryRun && needWrite {
		if err := config.SaveEntrance(*configFlag, config.EntranceUpdate{
			Path: path, Port: port, Epoch: epoch, Enabled: enabled, TTL: gate.FormatTTL(ttlNormalized),
		}); err != nil {
			return fmt.Errorf("write %s: %w", *configFlag, err)
		}
	}
	// key=value lines: the installer parses this with sed, no JSON parser on a
	// minimal box.
	fmt.Printf("path=%s\nport=%d\nepoch=%d\nttl=%s\n", path, port, epoch, ttl)
	return nil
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
