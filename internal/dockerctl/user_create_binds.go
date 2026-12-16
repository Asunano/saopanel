package dockerctl

// P11 single-container bind roots. A bind source is one of two things:
//
//   - an absolute host path, still limited to the panel roots the agent passes
//     in (www/, data/) and symlink-resolved before the check;
//   - a relative path ("./data", "data", "logs/app"), resolved under the
//     effective bind root and given a 0755 directory before Docker sees it.
//     ".." is rejected at normalization so it can never climb out.
//
// A bare name is a relative path, not a named volume: the P11 contract spells
// "data:/ctr" as <bind_root>/data. Named volumes are therefore no longer
// expressible through this closed vocabulary.
//
// Directories are created, never chowned: a non-root container that cannot
// write still gets the daemon's own permission error, which the page shows.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"
)

// forbiddenBindRoots are host trees an explicit bind root may not be or
// contain. /var/run covers the daemon socket; /proc /sys /dev are
// kernel-facing and must not receive mounts or created directories.
var forbiddenBindRoots = []string{"/var/run", "/proc", "/sys", "/dev"}

// normalizeBindRoot validates and canonicalises an explicit bind_root. An empty
// value stays empty here: the agent fills in the default (which depends on the
// resolved container name and the installation root).
func normalizeBindRoot(spec *protocol.DockerCreateSpec) error {
	raw := strings.TrimSpace(spec.BindRoot)
	if raw == "" {
		spec.BindRoot = ""
		return nil
	}
	root, err := checkBindRoot(raw)
	if err != nil {
		return err
	}
	spec.BindRoot = root
	return nil
}

// checkBindRoot is the lexical half of bind-root validation: absolute, not /,
// no "..", not one of the kernel/socket trees. Existing ancestor symlinks are
// resolved separately before anything is created.
func checkBindRoot(raw string) (string, error) {
	if len(raw) > maxMountPath || hasControl(raw) {
		return "", requestInvalid("bind_root 过长或含控制字符")
	}
	if !strings.HasPrefix(raw, "/") {
		return "", requestInvalid("bind_root 必须是绝对路径")
	}
	if hasDotDot(raw) {
		return "", requestInvalid("bind_root 不能包含 ..")
	}
	clean := filepath.Clean(raw)
	if clean == "/" {
		return "", requestInvalid("bind_root 不能是 /")
	}
	if forbiddenBindPath(clean) {
		return "", requestInvalid("bind_root 不能指向 /var/run、/proc、/sys 或 /dev")
	}
	return clean, nil
}

func forbiddenBindPath(p string) bool {
	for _, forbidden := range forbiddenBindRoots {
		if p == forbidden || strings.HasPrefix(p, forbidden+"/") {
			return true
		}
	}
	return false
}

// pendingBind is one syntactically valid mount before any directory is
// created. The two-phase order matters: a request that names an unauthorised
// absolute bind must fail before a relative bind has planted anything.
type pendingBind struct {
	bind     string
	source   string
	dest     string
	mode     string
	absolute bool
}

// userBinds enforces both root policies and returns the daemon-ready list, the
// directories this call created and the effective bind root. Absolute sources
// go through the existing www/data allowlist; relative sources resolve under
// bindRoot, are created 0755 and are re-checked after symlink resolution.
func userBinds(raw []string, roots []string, bindRoot string) ([]string, []string, string, error) {
	root, err := effectiveBindRoot(raw, bindRoot)
	if err != nil {
		return nil, nil, "", err
	}
	pending, err := parsePendingBinds(raw, roots)
	if err != nil {
		return nil, nil, "", err
	}
	out, created, err := materializeBinds(pending, root)
	if err != nil {
		return nil, nil, "", err
	}
	return out, created, root, nil
}

// effectiveBindRoot canonicalises the root a relative source resolves against.
// An empty argument is only allowed when no relative source exists.
func effectiveBindRoot(raw []string, bindRoot string) (string, error) {
	root := strings.TrimSpace(bindRoot)
	if root == "" {
		if hasRelativeBinds(raw) {
			return "", requestInvalid("相对挂载需要 bind 根目录")
		}
		return "", nil
	}
	return checkBindRoot(root)
}

// parsePendingBinds validates every mount before anything is created, so a bad
// absolute bind cannot leave an earlier relative bind's directory behind.
func parsePendingBinds(raw []string, roots []string) ([]pendingBind, error) {
	pending := make([]pendingBind, 0, len(raw))
	for _, item := range raw {
		bind, err := normalizeBindSyntax(item)
		if err != nil {
			return nil, err
		}
		source, dest, mode, ok := splitBind(bind)
		if !ok {
			return nil, requestInvalid("挂载格式无效")
		}
		absolute := strings.HasPrefix(source, "/")
		if absolute {
			if err := checkHostBind(source, roots); err != nil {
				return nil, err
			}
		}
		pending = append(pending, pendingBind{
			bind: bind, source: source, dest: dest, mode: mode, absolute: absolute,
		})
	}
	return pending, nil
}

// materializeBinds creates and rewrites relative sources. The root is checked
// before the first creation, so a symlinked ancestor cannot plant directories
// in /var/run or /proc.
func materializeBinds(pending []pendingBind, root string) ([]string, []string, error) {
	out := make([]string, 0, len(pending))
	created := make([]string, 0, len(pending))
	checked := false
	for _, item := range pending {
		if item.absolute {
			out = append(out, item.bind)
			continue
		}
		if !checked {
			if err := checkBindRootTarget(root); err != nil {
				return nil, nil, err
			}
			checked = true
		}
		target := filepath.Join(root, item.source)
		if !insideRoot(root, target) {
			return nil, nil, requestInvalid("相对挂载 " + item.source + " 越出 bind_root")
		}
		// The lexical check cannot see a symlink in the middle of the source, so
		// the existing prefix is resolved before anything is created: a link must
		// not make this call plant a directory outside the root.
		if err := checkBindTargetPrefix(root, target); err != nil {
			return nil, nil, err
		}
		made, err := ensureBindDir(target)
		if err != nil {
			return nil, nil, err
		}
		if made {
			created = append(created, target)
		}
		resolved, err := verifyResolvedBind(root, target)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, joinBind(resolved, item.dest, item.mode))
	}
	return out, created, nil
}

func hasRelativeBinds(raw []string) bool {
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		source := strings.TrimSpace(strings.SplitN(item, ":", 2)[0])
		if !strings.HasPrefix(source, "/") {
			return true
		}
	}
	return false
}

func splitBind(bind string) (source, dest, mode string, ok bool) {
	parts := strings.Split(bind, ":")
	switch len(parts) {
	case 2:
		return parts[0], parts[1], "", true
	case 3:
		return parts[0], parts[1], parts[2], true
	default:
		return "", "", "", false
	}
}

func joinBind(source, dest, mode string) string {
	if mode == "" {
		return source + ":" + dest
	}
	return source + ":" + dest + ":" + mode
}

// checkBindRootTarget resolves the deepest existing ancestor before the first
// mkdir, so a symlink such as /tmp/x -> /var/run is refused before any
// directory is planted.
func checkBindRootTarget(root string) error {
	target, err := resolveExistingPrefix(root)
	if err != nil {
		return requestInvalid("bind_root " + root + " 无法解析")
	}
	if forbiddenBindPath(target) {
		return requestInvalid("bind_root 解析后指向 /var/run、/proc、/sys 或 /dev")
	}
	return nil
}

// resolveExistingPrefix resolves symlinks in the existing prefix of p and
// appends the not-yet-created remainder.
func resolveExistingPrefix(p string) (string, error) {
	cur := filepath.Clean(p)
	var rest []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			target, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(rest) - 1; i >= 0; i-- {
				target = filepath.Join(target, rest[i])
			}
			return target, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p), nil
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

// ensureBindDir creates a relative bind source that does not exist yet. An
// existing file is a legitimate file bind and stays untouched. The returned
// bool is true only when this call created the directory, so created_dirs
// never claims a pre-existing path.
func ensureBindDir(path string) (bool, error) {
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.IsDir() || info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return false, nil
		}
		return false, requestInvalid("相对挂载源 " + path + " 不是文件或目录")
	case !errors.Is(err, fs.ErrNotExist):
		return false, requestInvalid("相对挂载源 " + path + " 无法访问")
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return false, requestInvalid("创建挂载目录 " + path + " 失败：" + err.Error())
	}
	// MkdirAll honours the process umask; the contract is 0755 for the
	// directory the user will see in the response.
	_ = os.Chmod(path, 0o755)
	return true, nil
}

// checkBindTargetPrefix resolves the deepest existing ancestor of a relative
// bind target and requires it to stay under the resolved root and outside the
// kernel/socket trees. It runs before the first mkdir; verifyResolvedBind then
// repeats the check on the created path.
func checkBindTargetPrefix(root, target string) error {
	resolvedRoot, err := resolveExistingPrefix(root)
	if err != nil {
		return requestInvalid("bind_root " + root + " 无法解析")
	}
	prefix, err := resolveExistingPrefix(target)
	if err != nil {
		return requestInvalid("相对挂载源 " + target + " 无法解析")
	}
	if !insideRoot(resolvedRoot, prefix) {
		return requestInvalid("相对挂载 " + target + " 越出 bind_root")
	}
	if forbiddenBindPath(prefix) {
		return requestInvalid("相对挂载 " + target + " 指向 /var/run、/proc、/sys 或 /dev")
	}
	return nil
}

// verifyResolvedBind re-checks the created source after symlink resolution: it
// must stay under the resolved bind root and outside the kernel/socket trees.
func verifyResolvedBind(root, target string) (string, error) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", requestInvalid("bind_root " + root + " 无法解析")
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", requestInvalid("相对挂载源 " + target + " 无法解析")
	}
	if !insideRoot(resolvedRoot, resolved) {
		return "", requestInvalid("相对挂载 " + target + " 越出 bind_root")
	}
	if forbiddenBindPath(resolved) {
		return "", requestInvalid("相对挂载 " + target + " 指向 /var/run、/proc、/sys 或 /dev")
	}
	return resolved, nil
}

func insideRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	return target == root || strings.HasPrefix(target, root+string(os.PathSeparator))
}

func checkHostBind(source string, roots []string) error {
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		return requestInvalid("挂载源 " + source + " 不存在")
	}
	clean := filepath.Clean(resolved)
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "" || root == "/" {
			continue
		}
		if clean == root || strings.HasPrefix(clean, root+string(os.PathSeparator)) {
			return nil
		}
	}
	return requestInvalid("挂载源 " + source + " 不在面板目录（www、data）内")
}
