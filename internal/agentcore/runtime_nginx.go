package agentcore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const nginxPlanTTL = 5 * time.Minute

var (
	defaultNginxPlans = newNginxPlanStore()
	nginxApplyMu      sync.Mutex
)

type nginxPlanRecord struct {
	hostname    string
	fingerprint string
	expires     time.Time
}

type nginxPlanStore struct {
	mu    sync.Mutex
	plans map[string]nginxPlanRecord
}

func newNginxPlanStore() *nginxPlanStore {
	return &nginxPlanStore{plans: make(map[string]nginxPlanRecord)}
}

func (s *nginxPlanStore) put(record nginxPlanRecord, now time.Time) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", &codedError{code: protocol.CodeTakeoverUnavailable, msg: "无法生成 nginx 计划令牌"}
	}
	token := hex.EncodeToString(raw[:])
	record.expires = now.Add(nginxPlanTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, old := range s.plans {
		if !now.Before(old.expires) {
			delete(s.plans, key)
		}
	}
	s.plans[token] = record
	return token, nil
}

func (s *nginxPlanStore) take(token string, now time.Time) (nginxPlanRecord, error) {
	token = strings.TrimSpace(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.plans[token]
	if ok {
		delete(s.plans, token)
	}
	if !ok || !now.Before(record.expires) {
		return nginxPlanRecord{}, &codedError{
			code: protocol.CodeTakeoverPlanInvalid, msg: "nginx 接管计划已过期或不存在，请重新预演",
		}
	}
	return record, nil
}

type nginxManager struct {
	root           string
	hostname       string
	platform       string
	euid           int
	runner         runtimeRunner
	now            func() time.Time
	includePath    string
	symlinkPath    string
	confDDir       string
	siteConfDir    string
	backupRoot     string
	binaryOverride string
	plans          *nginxPlanStore
	applyMu        *sync.Mutex
}

func newNginxManager(o Options) *nginxManager {
	root := agentRoot(o)
	layout := paths.Under(root)
	siteConfDir := o.Site.ConfDir
	if strings.TrimSpace(siteConfDir) == "" {
		siteConfDir = layout.SiteConf()
	}
	includePath := o.Site.IncludePath
	if strings.TrimSpace(includePath) == "" {
		includePath = layout.NginxInclude()
	}
	hostname, _ := os.Hostname()
	return &nginxManager{
		root: root, hostname: hostname, platform: runtime.GOOS, euid: currentEUID(),
		runner: execRuntimeRunner{}, now: time.Now,
		includePath: includePath, symlinkPath: filepath.Join(paths.NginxConfDir(), "saopanel.conf"),
		confDDir: paths.NginxConfDir(), siteConfDir: siteConfDir,
		backupRoot: filepath.Join(layout.Backups(), "nginx"),
		plans:      defaultNginxPlans, applyMu: &nginxApplyMu,
	}
}

func agentRoot(o Options) string {
	if strings.TrimSpace(o.Root) != "" {
		return filepath.Clean(o.Root)
	}
	if strings.TrimSpace(o.DataDir) != "" {
		return filepath.Clean(o.DataDir)
	}
	return paths.Root()
}

type nginxPlanState struct {
	Result        protocol.NginxAdoptResult
	PointerPath   string // where the include pointer symlink goes for this host
	ConfRaw       []byte
	ConfNew       []byte
	BodyRaw       []byte
	BodyExpected  []byte
	ConfMode      os.FileMode
	BodyExisted   bool
	BodyChanged   bool
	HostChanged   bool
	SymlinkNeeded bool
	Fingerprint   string
}

func (m *nginxManager) plan(ctx context.Context, issueToken bool) (*nginxPlanState, error) {
	ok, code := nginxPlatform(m.platform, m.euid)
	if !ok {
		return nil, &codedError{code: code, msg: codeMessage(code)}
	}
	bin, managed, err := m.nginxBinary()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, runtimeProbeTimeout)
	stdout, stderr, err := m.runner.Run(ctx, bin, "-V")
	cancel()
	if err != nil {
		return nil, &codedError{code: protocol.CodeNginxUnavailable,
			msg: "nginx -V 失败：" + trimRuntimeOutput(runtimeOutput(stdout, stderr))}
	}
	rawVersion := runtimeOutput(stdout, stderr)
	confPath, prefix, version := nginxCompiledInfo(rawVersion)
	if confPath == "" || !filepath.IsAbs(confPath) {
		return nil, &codedError{code: protocol.CodeNginxUnavailable,
			msg: "无法从 nginx -V 解析 --conf-path"}
	}
	confRaw, err := os.ReadFile(confPath)
	if err != nil {
		return nil, &codedError{code: protocol.CodeNginxConfUnavailable,
			msg: "无法读取宿主 nginx 配置"}
	}
	confInfo, err := os.Stat(confPath)
	if err != nil {
		return nil, &codedError{code: protocol.CodeNginxConfUnavailable,
			msg: "无法读取宿主 nginx 配置信息"}
	}
	state, err := m.buildState(bin, version, confPath, prefix, confRaw, confInfo.Mode().Perm(), managed)
	if err != nil {
		return nil, err
	}
	if issueToken {
		token, err := m.plans.put(nginxPlanRecord{
			hostname: m.hostname, fingerprint: state.Fingerprint,
		}, m.now())
		if err != nil {
			return nil, err
		}
		state.Result.PlanToken = token
	}
	return state, nil
}

func (m *nginxManager) nginxBinary() (string, bool, error) {
	managed := appCurrentExists(m.root, "nginx")
	if managed {
		return "", managed, &codedError{code: protocol.CodeNginxAlreadyManaged,
			msg: "面板自己的 nginx 已受管理，不存在需要接管的宿主 nginx"}
	}
	if m.binaryOverride != "" {
		return m.binaryOverride, managed, nil
	}
	detector := &runtimeDetector{root: m.root, runner: m.runner}
	for _, spec := range runtimeSpecs(m.root) {
		if spec.Name != "nginx" {
			continue
		}
		bin, ok := detector.binary(spec.Binaries)
		if !ok {
			return "", managed, &codedError{code: protocol.CodeNginxUnavailable,
				msg: "宿主没有可用的 nginx 二进制"}
		}
		return bin, managed, nil
	}
	return "", managed, &codedError{code: protocol.CodeNginxUnavailable, msg: "未配置 nginx 探测"}
}

func (m *nginxManager) buildState(bin, version, confPath, prefix string, confRaw []byte,
	confMode os.FileMode, managed bool) (*nginxPlanState, error) {
	info := scanNginxConfig(confRaw)
	if !info.HTTP {
		return nil, &codedError{code: protocol.CodeNginxConfigInvalid,
			msg: "宿主 nginx 配置没有可识别的 http{} 块"}
	}
	pointer, hostInclude, err := m.pointerTarget(info, confPath, prefix)
	if err != nil {
		return nil, err
	}
	bodyExpected := []byte(includeBody(m.siteConfDir))
	bodyRaw, bodyExists, err := readRuntimeOptional(m.includePath)
	if err != nil {
		return nil, &codedError{code: protocol.CodeTakeoverUnavailable, msg: "无法读取面板 nginx include 文件"}
	}
	symlink, err := symlinkStatus(pointer, m.includePath)
	if err != nil {
		return nil, err
	}
	confNew := confRaw
	if !hostInclude {
		confNew, err = insertHTTPInclude(confRaw, info.HTTPBrace, filepath.Join(filepath.Dir(pointer), "*.conf"))
		if err != nil {
			return nil, &codedError{code: protocol.CodeNginxConfigInvalid, msg: "无法安全插入 conf.d include"}
		}
	}
	bodyChanged := !bodyExists || !bytes.Equal(bodyRaw, bodyExpected)
	state := &nginxPlanState{
		PointerPath: pointer,
		ConfRaw:     confRaw, ConfNew: confNew, BodyRaw: bodyRaw, BodyExpected: bodyExpected,
		ConfMode:    confMode,
		BodyExisted: bodyExists, BodyChanged: bodyChanged,
		HostChanged: !hostInclude, SymlinkNeeded: symlink == "missing",
	}
	state.Result = m.baseResult(bin, version, confPath, managed)
	state.Result.SymlinkPath = pointer
	state.Result.SymlinkOK = symlink == "ok"
	state.Result.BodyOK = !bodyChanged
	state.Result.HostInclude = hostInclude
	state.Result.Changed = bodyChanged || symlink != "ok" || !hostInclude
	state.Result.State = "pending"
	if !state.Result.Changed {
		state.Result.State = "adopted"
	}
	state.Result.BackupTarget = ""
	if state.HostChanged {
		state.Result.BackupTarget = m.backupTarget()
	}
	state.Result.Diff = m.planDiff(confPath, confRaw, confNew, bodyRaw, bodyExpected, symlink, pointer)
	state.Result.Steps = m.steps(state.Result)
	state.Fingerprint = fingerprintState(m, confPath, state)
	return state, nil
}

func (m *nginxManager) baseResult(bin, version, confPath string, managed bool) protocol.NginxAdoptResult {
	return protocol.NginxAdoptResult{
		Hostname: m.hostname, NginxBin: bin, NginxVersion: version,
		ConfPath: confPath, IncludePath: m.includePath, SymlinkPath: m.symlinkPath,
		SymlinkTarget: m.includePath, ManagedByPanel: managed,
	}
}

func (m *nginxManager) planDiff(confPath string, confRaw, confNew, bodyRaw, bodyExpected []byte,
	symlink, pointer string) string {
	var parts []string
	if d := lineDiff(m.includePath, bodyRaw, bodyExpected); d != "" {
		parts = append(parts, d)
	}
	if d := lineDiff(confPath, confRaw, confNew); d != "" {
		parts = append(parts, d)
	}
	if symlink == "missing" {
		parts = append(parts, fmt.Sprintf("symlink %s -> %s\n", pointer, m.includePath))
	}
	return strings.Join(parts, "\n")
}

func (m *nginxManager) steps(result protocol.NginxAdoptResult) []string {
	if !result.Changed {
		return nil
	}
	var steps []string
	if !result.BodyOK {
		steps = append(steps, "写入面板 include 文件 "+m.includePath)
	}
	if !result.SymlinkOK {
		steps = append(steps, "创建符号链接 "+result.SymlinkPath+" -> "+m.includePath)
	}
	if !result.HostInclude {
		steps = append(steps, "备份宿主 nginx.conf 到 "+result.BackupTarget)
		steps = append(steps, "在宿主 nginx.conf 的 http{} 内加入 "+filepath.Join(m.confDDir, "*.conf"))
	}
	steps = append(steps, "运行 nginx -t", "运行 nginx -s reload")
	return steps
}

func readRuntimeOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return data, true, nil
	}
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	return nil, false, err
}

func symlinkStatus(path, target string) (string, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "missing", nil
	}
	if err != nil {
		return "", &codedError{code: protocol.CodeTakeoverUnavailable, msg: "无法检查 nginx conf.d 符号链接"}
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "conflict", &codedError{code: protocol.CodeNginxIncludeConflict,
			msg: "宿主 conf.d/saopanel.conf 已存在且不是本面板的符号链接"}
	}
	got, err := os.Readlink(path)
	if err != nil || filepath.Clean(got) != filepath.Clean(target) {
		return "conflict", &codedError{code: protocol.CodeNginxIncludeConflict,
			msg: "宿主 conf.d/saopanel.conf 指向了另一个目标"}
	}
	return "ok", nil
}

func (m *nginxManager) backupTarget() string {
	stamp := m.now().UTC().Format("20060102-150405.000000000")
	return filepath.Join(m.backupRoot, stamp)
}

func nginxPlatform(platform string, euid int) (bool, string) {
	if platform != "linux" {
		return false, protocol.CodeTakeoverUnsupportedOS
	}
	if euid != 0 {
		return false, protocol.CodeTakeoverNotRoot
	}
	return true, ""
}

func codeMessage(code string) string {
	switch code {
	case protocol.CodeTakeoverUnsupportedOS:
		return "nginx 接管只支持 Linux"
	case protocol.CodeTakeoverNotRoot:
		return "nginx 接管需要 root agent"
	default:
		return code
	}
}

func fingerprintState(m *nginxManager, confPath string, state *nginxPlanState) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%x\n%x\n%x\n%v\n%v\n%s\n%s\n",
		state.Result.NginxBin, confPath, sha256.Sum256(state.ConfRaw),
		sha256.Sum256(state.BodyRaw), sha256.Sum256(state.BodyExpected), state.Result.HostInclude,
		state.Result.SymlinkOK, state.Result.SymlinkTarget, state.Result.SymlinkPath)
	return hex.EncodeToString(h.Sum(nil))
}

func trimRuntimeOutput(raw []byte) string {
	return strings.TrimSpace(strings.ToValidUTF8(string(raw), "\uFFFD"))
}
