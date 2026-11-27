package appstore

// What the machine already provides, so an app can be installed on a host that
// runs nginx/PHP/MySQL from its own packages instead of from the store.
//
// This is the single-host answer: the panel probes the box it runs on, which is
// also the node the store installs on (jobs default to "local"). A remote node
// needs the agent to report its own capabilities, which is a protocol change and
// a separate piece of work.

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// nginxPCPaths are where every distribution puts the binary. PATH is not
// trusted: the panel unit's PATH is systemd's default, not the operator's.
var nginxPaths = []string{
	"/usr/sbin/nginx", "/usr/local/sbin/nginx", "/sbin/nginx", "/usr/local/bin/nginx",
}

// phpSockGlobs are the socket directories a distro php-fpm creates. The socket
// name carries the version, which is what makes the capability name honest.
var phpSockGlobs = []string{
	"/run/php/php*-fpm.sock",
	"/var/run/php/php*-fpm.sock",
}

// mysqlSockets are the local socket files a server creates when it listens on
// unix sockets only.
var mysqlSockets = []string{"/run/mysqld/mysqld.sock", "/var/run/mysqld/mysqld.sock"}

var phpSockPattern = regexp.MustCompile(`php(\d+)\.(\d+)-fpm\.sock$`)

// HostCapabilities reports the capabilities this machine provides by itself.
func HostCapabilities() []string {
	var out []string
	for _, p := range nginxPaths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			out = append(out, "web-server")
			break
		}
	}
	out = append(out, phpCapabilities()...)
	if mysqlReachable() {
		out = append(out, "mysql")
	}
	return out
}

func phpCapabilities() []string {
	seen := map[string]bool{}
	var out []string
	for _, glob := range phpSockGlobs {
		matches, err := filepath.Glob(glob)
		if err != nil {
			continue
		}
		for _, m := range matches {
			cap, ok := phpSocketCapability(m)
			if !ok || seen[cap] {
				continue
			}
			seen[cap] = true
			out = append(out, cap)
		}
	}
	return out
}

// phpSocketCapability turns /run/php/php8.3-fpm.sock into php83_fpm: the
// capability names the version because the manifest asks for a version.
func phpSocketCapability(path string) (string, bool) {
	m := phpSockPattern.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return "", false
	}
	return "php" + m[1] + m[2] + "_fpm", true
}

func mysqlReachable() bool {
	for _, sock := range mysqlSockets {
		if fi, err := os.Stat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return true
		}
	}
	conn, err := net.DialTimeout("tcp", "127.0.0.1:3306", 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// mergeCapabilities unions the installed apps' capabilities with the host's,
// lowercased and de-duplicated.
func mergeCapabilities(installed, host []string) map[string]bool {
	out := make(map[string]bool, len(installed)+len(host))
	for _, c := range append(append([]string{}, installed...), host...) {
		c = strings.ToLower(strings.TrimSpace(c))
		if c != "" {
			out[c] = true
		}
	}
	return out
}
