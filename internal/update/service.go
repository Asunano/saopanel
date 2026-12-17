package update

// Service checks the signed release feed. It never downloads a package or
// restarts anything: the result is a status the UI renders and an operator
// copies into `install.sh --upgrade`.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/mirror"
	"saopanel/internal/core/rt"
)

var (
	// ErrDisabled means automatic update checking is switched off. A manual
	// check still runs while this is false; only the background loop stops.
	ErrDisabled = errors.New("update checking is disabled")
	// ErrNoURL means update.url is explicitly empty.
	ErrNoURL = errors.New("update.url is empty")
	// ErrNoPubKey means no pinned release key is configured.
	ErrNoPubKey = errors.New("update.pubkey is not configured")
	// ErrRateLimited protects the manual endpoint from being used as a probe.
	ErrRateLimited = errors.New("update check rate limited")
	// ErrBusy means another check is already running.
	ErrBusy             = errors.New("update check already running")
	errNoSettingsLoader = errors.New("no settings loader")
)

// Options wires the checker.
type Options struct {
	CurrentVersion string
	Arch           string
	DataDir        string
	Settings       Settings
	// LoadSettings rereads panel.yaml after the settings page saves. Nil keeps
	// the boot-time policy.
	LoadSettings func() (Settings, error)
	Logger       *slog.Logger
	Client       *http.Client
	Now          func() time.Time
	StartupDelay time.Duration
	// BackgroundEvery is how often the loop wakes to ask "is a check due?".
	BackgroundEvery time.Duration
	// ManualEvery is the minimum spacing between POST /update/check calls.
	ManualEvery time.Duration
}

// Service is safe for concurrent use.
type Service struct {
	opts Options
	mu   sync.Mutex

	settings   Settings
	cache      cacheState
	checking   bool
	requested  string
	lastManual time.Time
	started    atomic.Bool
}

// New builds the checker and loads the last cached result.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Arch == "" {
		o.Arch = "amd64"
	}
	o.Arch = ArchName(o.Arch)
	if o.StartupDelay <= 0 {
		o.StartupDelay = 2 * time.Minute
	}
	if o.BackgroundEvery <= 0 {
		o.BackgroundEvery = 15 * time.Minute
	}
	if o.ManualEvery <= 0 {
		o.ManualEvery = 30 * time.Second
	}
	s := &Service{opts: o}
	s.settings = normalizeSettings(o.Settings)
	s.cache = s.readCache()
	return s
}

func normalizeSettings(in Settings) Settings {
	in.Channel = strings.ToLower(strings.TrimSpace(in.Channel))
	if in.Channel == "" {
		in.Channel = "stable"
	}
	in.URL = strings.TrimSpace(in.URL)
	in.PubKey = strings.TrimSpace(in.PubKey)
	if in.IntervalHours <= 0 {
		in.IntervalHours = 24
	}
	in.MirrorMode = mirror.ModeOrDefault(in.MirrorMode)
	return in
}

// Start launches the delayed, throttled background check.
func (s *Service) Start(ctx context.Context) {
	if s == nil || !s.started.CompareAndSwap(false, true) {
		return
	}
	s.reconcileInstallTasks()
	rt.Go("update.check", func(context.Context) { s.loop(ctx) })
}

func (s *Service) loop(ctx context.Context) {
	timer := time.NewTimer(s.opts.StartupDelay)
	select {
	case <-ctx.Done():
		timer.Stop()
		return
	case <-timer.C:
	}
	_, _ = s.CheckIfDue(ctx)
	ticker := time.NewTicker(s.opts.BackgroundEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.CheckIfDue(ctx)
		}
	}
}

// Reload picks up a policy saved by the settings page.
func (s *Service) Reload() error {
	if s.opts.LoadSettings == nil {
		return errNoSettingsLoader
	}
	st, err := s.opts.LoadSettings()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = normalizeSettings(st)
	s.mu.Unlock()
	return nil
}

// ApplySettings swaps the policy without rereading panel.yaml. It exists for
// the settings handler after a save when no loader is wired (tests, module
// command) and for callers that already hold the resolved values.
func (s *Service) ApplySettings(st Settings) {
	s.mu.Lock()
	s.settings = normalizeSettings(st)
	s.mu.Unlock()
}

// Settings returns a copy of the current policy.
func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// Status merges the cached result with the current policy.
func (s *Service) Status() Status {
	s.mu.Lock()
	st, c := s.settings, s.cache
	s.mu.Unlock()
	st = normalizeSettings(st)
	analysis := Analyze(c.Manifest, st.Channel, s.opts.CurrentVersion, s.opts.Arch)
	out := Status{
		Current:       s.opts.CurrentVersion,
		Arch:          s.opts.Arch,
		Channel:       st.Channel,
		Enabled:       st.Enabled,
		AutoInstall:   st.AutoInstall,
		Latest:        analysis.Latest,
		CheckedAt:     c.LastAttemptAt,
		LastSuccessAt: c.LastSuccessAt,
		Error:         c.Error,
		URL:           st.URL,
		ResolvedURL:   st.url(),
		MirrorMode:    st.MirrorMode,
		PubKey:        st.PubKey,
		PubKeySet:     st.PubKey != "",
		IntervalHours: st.IntervalHours,
		Assets:        map[string]Asset{},
	}
	applyAnalysis(&out, analysis)
	if out.CheckedAt == "" {
		out.CheckedAt = c.LastSuccessAt
	}
	return out
}

func applyAnalysis(out *Status, a Analysis) {
	out.Available = a.Available
	out.DowngradeBlocked = a.DowngradeBlocked
	if a.Release != nil {
		out.Notes = a.Release.Notes
		out.ReleasedAt = a.Release.ReleasedAt
		for arch, asset := range a.Release.Arch {
			out.Assets[arch] = asset
		}
	}
	if out.Error == "" {
		out.Error = analysisError(a.Reason)
	}
	if a.Available {
		out.UpgradeCommand = fmt.Sprintf("sudo sp update --version %s", a.Latest)
	}
}

func analysisError(reason string) string {
	switch reason {
	case "channel_mismatch":
		return "release feed channel does not match the configured channel"
	case "no_asset_for_arch":
		return "release feed has no package for this architecture"
	case "invalid_current_version":
		return "current build has no comparable version; update checks are disabled for it"
	case "downgrade_blocked":
		return "release feed is older than this installation; downgrade is blocked"
	default:
		return ""
	}
}

// CheckNow runs a manual check, rate limited so it cannot be used as a probe.
// The automatic-check switch does not gate this path: an operator asking for
// a check now is explicit, even when the daily background check is off.
func (s *Service) CheckNow(ctx context.Context) (Status, error) {
	st, err := s.begin(true)
	if err != nil {
		return s.Status(), err
	}
	return s.run(ctx, st)
}

// CheckIfDue runs a background check only when the interval has elapsed.
func (s *Service) CheckIfDue(ctx context.Context) (bool, error) {
	if !s.autoCheckEnabled() || !s.due() {
		return false, nil
	}
	st, err := s.begin(false)
	if err != nil {
		return false, err
	}
	_, err = s.run(ctx, st)
	return true, err
}

func (s *Service) begin(manual bool) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checking {
		return Settings{}, ErrBusy
	}
	if !manual && !s.settings.Enabled {
		return Settings{}, ErrDisabled
	}
	if err := checkable(s.settings); err != nil {
		return Settings{}, err
	}
	now := s.opts.Now()
	if manual && !s.lastManual.IsZero() && now.Sub(s.lastManual) < s.opts.ManualEvery {
		return Settings{}, ErrRateLimited
	}
	if manual {
		s.lastManual = now
	}
	s.checking = true
	return s.settings, nil
}

func (s *Service) run(ctx context.Context, st Settings) (Status, error) {
	defer func() {
		s.mu.Lock()
		s.checking = false
		s.mu.Unlock()
	}()
	attempt := s.opts.Now().UTC().Format(time.RFC3339)
	manifest, err := s.fetchManifest(ctx, st)
	s.commit(attempt, manifest, err)
	status := s.Status()
	if err == nil && status.Available && st.AutoInstall && status.Latest != "" {
		s.mu.Lock()
		already := s.requested == status.Latest
		s.mu.Unlock()
		if !already {
			if _, applyErr := s.RequestInstall(status.Latest); applyErr != nil {
				s.opts.Logger.Warn("update auto-install request failed", "version", status.Latest, "err", applyErr)
			}
		}
	}
	return status, err
}

var requestedVersionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// RequestInstall writes the atomic request the root updater path unit watches.
// The panel process runs as an unprivileged user; it never executes the
// installer itself. Empty or unsafe versions are rejected here and again by
// the root runner.
func (s *Service) RequestInstall(version string) (string, error) {
	version = strings.TrimSpace(version)
	if !requestedVersionRe.MatchString(version) {
		return "", fmt.Errorf("invalid update version %q", version)
	}
	dir := filepath.Join(s.opts.DataDir, "state")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "update-request-*.tmp")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	defer os.Remove(name)
	taskID := s.queueInstallTask(version)
	if _, err := tmp.WriteString(version + "\n" + taskID + "\n"); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(name, filepath.Join(dir, "update.request")); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.requested = version
	s.mu.Unlock()
	return taskID, nil
}

func (s *Service) commit(attempt string, manifest *Manifest, err error) {
	s.mu.Lock()
	next := cacheState{
		LastAttemptAt: attempt,
		LastSuccessAt: s.cache.LastSuccessAt,
		Manifest:      s.cache.Manifest,
	}
	if err != nil {
		next.Error = err.Error()
	} else {
		next.LastSuccessAt = attempt
		next.Manifest = manifest
	}
	s.cache = next
	s.mu.Unlock()
	if saveErr := s.saveCache(next); saveErr != nil {
		s.opts.Logger.Warn("update cache write failed", "err", saveErr)
	}
}

func (s *Service) due() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache.LastAttemptAt == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339, s.cache.LastAttemptAt)
	if err != nil {
		return true
	}
	hours := s.settings.IntervalHours
	if hours <= 0 {
		hours = 24
	}
	return s.opts.Now().Sub(last) >= time.Duration(hours)*time.Hour
}
