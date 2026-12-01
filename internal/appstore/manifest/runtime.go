package manifest

// Runtime is how an app's binary is started and tested.
//
// The old form was the scalar `runtime: systemd`; it carried no executable,
// because the only app was nginx and the installer had nginx paths written into
// the unit. The mapping form names the executable and its arguments, so the
// installer no longer has an app-specific branch. The scalar form still parses
// (old manifests must not break the store) but ValidateForInstall refuses it:
// an old manifest has to be re-rendered before it can be installed or upgraded.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Runtime is the service-manager contract of one app.
type Runtime struct {
	// Kind is the service manager: systemd or docker. Empty is the historical
	// systemd default.
	Kind string `yaml:"kind,omitempty"`
	// Executable is a clean path relative to the app's version prefix.
	Executable string `yaml:"executable,omitempty"`
	// Args are passed to the executable by ExecStart. {prefix} is replaced
	// with the absolute version prefix.
	Args []string `yaml:"args,omitempty"`
	// TestArgs are passed by ExecStartPre and by the pre-install config test.
	TestArgs []string `yaml:"test_args,omitempty"`
	// ReloadSignal becomes ExecReload=/bin/kill -<signal> $MAINPID.
	ReloadSignal string `yaml:"reload_signal,omitempty"`
	// RuntimeDirectory is a path under /run that systemd creates for the
	// service, owned by the service account. PHP-FPM uses it for its socket.
	RuntimeDirectory string `yaml:"runtime_directory,omitempty"`
	// User is the account the unit and everything it starts runs as. Empty means
	// the panel's service account. An app that executes other people's code
	// names its own account: PHP-FPM runs site PHP, and a site sharing the
	// panel's UID can read the panel's database, keys and node token.
	User string `yaml:"user,omitempty"`
	// Group is the group the unit and everything it starts run as. Empty means
	// the runtime user's own group. A database server names a shared group so
	// the panel can reach its socket and data directory without root.
	Group string `yaml:"group,omitempty"`
	// LogDir is a directory under the layout's log slot that the installer
	// creates and hands to the service account before the config test.
	LogDir string `yaml:"log_dir,omitempty"`
	// DataDir asks the installer for <root>/data/<id>, owned by the runtime
	// user and, when set, group. A database server needs a directory it can
	// write before its first start (initdb, mariadb-install-db); nothing else
	// does.
	DataDir bool `yaml:"data_dir,omitempty"`
	// Capabilities are Linux capability names, mapped to CAP_* for systemd.
	Capabilities []string `yaml:"capabilities,omitempty"`
}

var (
	runtimeReloadSignals = map[string]bool{
		"HUP": true, "USR1": true, "USR2": true, "QUIT": true, "TERM": true,
	}
	runtimeCapabilities = map[string]string{
		"net_bind_service": "CAP_NET_BIND_SERVICE",
	}
)

// UnmarshalYAML accepts both the legacy scalar and the mapping form. Keeping
// the scalar readable is what lets a panel upgrade still load an old nginx
// manifest; the install path then tells the operator to migrate it.
func (r *Runtime) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		r.Kind = strings.TrimSpace(value.Value)
		return nil
	}
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("runtime must be systemd or a mapping")
	}
	allowed := map[string]bool{
		"kind": true, "executable": true, "args": true, "test_args": true,
		"reload_signal": true, "runtime_directory": true, "log_dir": true,
		"capabilities": true, "user": true, "group": true, "data_dir": true,
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		if key := value.Content[i].Value; !allowed[key] {
			return fmt.Errorf("runtime has an unknown field %q", key)
		}
	}
	type raw Runtime
	var x raw
	if err := value.Decode(&x); err != nil {
		return err
	}
	*r = Runtime(x)
	return nil
}

// Validate checks the fields that are present. It deliberately does not
// require Executable: legacy manifests have to remain readable so the store
// still lists them and installed apps keep running.
func (r Runtime) Validate() error {
	if r.Kind != "" && r.Kind != "systemd" && r.Kind != "docker" {
		return fmt.Errorf("runtime.kind %q: only systemd and docker are supported", r.Kind)
	}
	if r.Executable != "" {
		if err := validateRuntimeExecutable(r.Executable); err != nil {
			return err
		}
	}
	if r.RuntimeDirectory != "" {
		if err := validateRuntimeRelativePath("runtime.runtime_directory", r.RuntimeDirectory); err != nil {
			return err
		}
	}
	if r.User != "" {
		if err := validateRuntimeUser(r.User); err != nil {
			return err
		}
	}
	if r.Group != "" {
		if err := validateRuntimeGroup(r.Group); err != nil {
			return err
		}
	}
	if r.LogDir != "" {
		clean := path.Clean(r.LogDir)
		if !strings.HasPrefix(clean, "/") || clean == "/" || strings.Contains(clean, "..") {
			return fmt.Errorf("runtime.log_dir must be an absolute path below the log slot")
		}
	}
	for _, args := range [][]string{r.Args, r.TestArgs} {
		for _, arg := range args {
			if err := validateRuntimeArg(arg); err != nil {
				return err
			}
		}
	}
	if r.ReloadSignal != "" && !runtimeReloadSignals[r.ReloadSignal] {
		return fmt.Errorf("runtime.reload_signal %q is not one of HUP, USR1, USR2, QUIT, TERM", r.ReloadSignal)
	}
	for _, cap := range r.Capabilities {
		if _, ok := runtimeCapabilities[cap]; !ok {
			return fmt.Errorf("runtime.capabilities %q is not a supported capability", cap)
		}
	}
	return nil
}

// ValidateForInstall is the stricter contract used by the installer. A legacy
// scalar runtime has no executable and is refused here, not at Load time.
func (r Runtime) ValidateForInstall() error {
	if r.Kind == "docker" {
		return r.Validate()
	}
	if strings.TrimSpace(r.Executable) == "" {
		return errors.New("runtime.executable is required; legacy manifests must be re-rendered")
	}
	return r.Validate()
}

// SystemdCapabilities maps the manifest's names onto systemd's CAP_* names.
// Validate rejects unknown names, so this is called after validation.
func (r Runtime) SystemdCapabilities() []string {
	out := make([]string, 0, len(r.Capabilities))
	for _, cap := range r.Capabilities {
		if name := runtimeCapabilities[cap]; name != "" {
			out = append(out, name)
		}
	}
	return out
}

func validateRuntimeExecutable(p string) error {
	return validateRuntimeRelativePath("runtime.executable", p)
}

// runtimeUserPattern is what an account name may look like. systemd accepts the
// same characters, and the panel never creates the account from a manifest: the
// installer only names one that already exists.
var runtimeUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// validateRuntimeUser refuses an account the panel will not run an app as.
//
// root is refused even though a manifest is root-owned data: a unit that runs
// as root is the one mistake this field must not be able to express, and the
// agent's own unit already writes files as root for a different purpose.
func validateRuntimeUser(name string) error {
	if name == "root" {
		return errors.New("runtime.user must not be root; a managed unit runs as its own account")
	}
	if !runtimeUserPattern.MatchString(name) {
		return fmt.Errorf("runtime.user %q is not a lowercase account name", name)
	}
	return nil
}

// validateRuntimeGroup accepts the same shape as an account name. root is
// refused for the same reason: a group named root would hand an app the host's
// administrative group.
func validateRuntimeGroup(name string) error {
	if name == "root" {
		return errors.New("runtime.group must not be root; a managed unit runs in its own group")
	}
	if !runtimeUserPattern.MatchString(name) {
		return fmt.Errorf("runtime.group %q is not a lowercase group name", name)
	}
	return nil
}

func validateRuntimeRelativePath(field, p string) error {
	if strings.HasPrefix(p, "/") || strings.Contains(p, ":") ||
		strings.ContainsAny(p, "\\\x00\r\n") {
		return fmt.Errorf("%s %q must be a clean relative path", field, p)
	}
	if clean := path.Clean(p); clean != p || clean == "." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%s %q must be a clean relative path", field, p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%s %q must not contain ., .. or empty segments", field, p)
		}
	}
	return nil
}

func validateRuntimeArg(arg string) error {
	if strings.ContainsAny(arg, "\x00\r\n") {
		return errors.New("runtime args must not contain NUL or newlines")
	}
	rest := strings.ReplaceAll(arg, "{prefix}", "")
	if strings.ContainsAny(rest, "{}") {
		return fmt.Errorf("runtime arg %q has an unknown placeholder", arg)
	}
	return nil
}
