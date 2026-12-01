// Package selfbackup owns the panel's own SQLite backups.
//
// The database is the one file whose loss cannot be recovered from a site
// backup, so it gets its own daily VACUUM INTO snapshot. The service also
// provides the CLI restore path: validation, integrity checks and a
// pre-restore safety copy, never a silent empty database.
package selfbackup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"saopanel/internal/config"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/rt"

	_ "modernc.org/sqlite"
)

// Manifest is written next to every backup. It is enough to validate a file
// without opening the panel again.
type Manifest struct {
	File          string    `json:"file"`
	Version       string    `json:"version"`
	Commit        string    `json:"commit"`
	Schema        string    `json:"schema"`
	CreatedAt     time.Time `json:"created_at"`
	Size          int64     `json:"size"`
	SHA256        string    `json:"sha256"`
	Integrity     string    `json:"integrity"`
	AuthKeyFile   string    `json:"auth_key_file,omitempty"`
	AuthKeySHA256 string    `json:"auth_key_sha256,omitempty"`
	ConfigFile    string    `json:"config_file,omitempty"`
	ConfigSHA256  string    `json:"config_sha256,omitempty"`
}

// Backup is the list/status view of one snapshot.
type Backup struct {
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	Size          int64     `json:"size"`
	SHA256        string    `json:"sha256,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	Schema        string    `json:"schema,omitempty"`
	Version       string    `json:"version,omitempty"`
	Commit        string    `json:"commit,omitempty"`
	Integrity     string    `json:"integrity,omitempty"`
	AuthKeySHA256 string    `json:"auth_key_sha256,omitempty"`
}

// Status is what the maintenance UI reads.
type Status struct {
	Enabled   bool       `json:"enabled"`
	Dir       string     `json:"dir"`
	Keep      int        `json:"keep"`
	At        string     `json:"at"`
	LastRun   *time.Time `json:"last_run,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	NextRun   time.Time  `json:"next_run"`
	Running   bool       `json:"running"`
	Backups   []Backup   `json:"backups"`
}

// Options wires the service.
type Options struct {
	DB          *sql.DB
	DBPath      string
	Dir         string
	AuthKeyPath string
	ConfigPath  string
	Version     string
	Commit      string
	Enabled     bool
	Keep        int
	At          string
	Logger      *slog.Logger
	Now         func() time.Time
}

// Service owns the schedule and the single run lock.
type Service struct {
	mu          sync.Mutex
	db          *sql.DB
	dbPath      string
	dir         string
	authKeyPath string
	configPath  string
	version     string
	commit      string
	enabled     bool
	keep        int
	at          string
	hour        int
	minute      int
	log         *slog.Logger
	now         func() time.Time

	running   bool
	lastRun   time.Time
	lastError string
}

// New validates the schedule and returns the service.
func New(o Options) (*Service, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.DBPath == "" {
		return nil, fmt.Errorf("selfbackup: database path is empty")
	}
	if o.Dir == "" {
		return nil, fmt.Errorf("selfbackup: backup directory is empty")
	}
	if o.Keep <= 0 {
		o.Keep = 7
	}
	if o.At == "" {
		o.At = "03:10"
	}
	hour, minute, err := config.ParseClock(o.At)
	if err != nil {
		return nil, err
	}
	configPath := strings.TrimSpace(o.ConfigPath)
	if configPath == "" {
		configPath = configPathForDB(o.DBPath)
	}
	return &Service{
		db: o.DB, dbPath: filepath.Clean(o.DBPath), dir: filepath.Clean(o.Dir),
		authKeyPath: o.AuthKeyPath, configPath: configPath,
		version: o.Version, commit: o.Commit,
		enabled: o.Enabled, keep: o.Keep, at: o.At, hour: hour, minute: minute,
		log: o.Logger, now: o.Now,
	}, nil
}

// Start launches the daily scheduler.
func (s *Service) Start(ctx context.Context) {
	if !s.enabled {
		return
	}
	rt.Go("panel.selfbackup", func(context.Context) { s.loop(ctx) })
}

func (s *Service) loop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.due(s.now()) {
				if _, err := s.Run(ctx); err != nil && !errors.Is(err, ErrBusy) {
					s.log.Warn("panel self-backup failed", "err", err)
				}
			}
		}
	}
}

func (s *Service) due(now time.Time) bool {
	s.mu.Lock()
	last := s.lastRun
	s.mu.Unlock()
	at := time.Date(now.Year(), now.Month(), now.Day(), s.hour, s.minute, 0, 0, now.Location())
	if now.Before(at) {
		return false
	}
	if last.IsZero() {
		return true
	}
	return last.Before(at)
}

// Run creates one backup. A failure leaves the previous files untouched.
func (s *Service) Run(ctx context.Context) (Backup, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return Backup{}, ErrBusy
	}
	s.running = true
	s.mu.Unlock()

	b, err := s.create(ctx)
	s.mu.Lock()
	s.running = false
	s.lastRun = s.now()
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
	}
	s.mu.Unlock()
	if err != nil {
		audit.Emit(ctx, audit.Event{
			Actor: "panel", Event: "panel.backup_failed", Module: "logs",
			Extra: map[string]any{"err": err.Error()},
		})
		return Backup{}, err
	}
	audit.Emit(ctx, audit.Event{
		Actor: "panel", Event: "panel.backup", Module: "logs",
		Path: b.Path, SHA256: b.SHA256,
		Extra: map[string]any{"bytes": b.Size, "schema": b.Schema},
	})
	return b, nil
}

// Status lists the snapshots and the schedule.
func (s *Service) Status() Status {
	s.mu.Lock()
	st := Status{
		Enabled: s.enabled, Dir: s.dir, Keep: s.keep, At: s.at,
		LastError: s.lastError, Running: s.running,
	}
	if !s.lastRun.IsZero() {
		t := s.lastRun
		st.LastRun = &t
	}
	s.mu.Unlock()
	if s.enabled {
		st.NextRun = s.nextRun(s.now())
	}
	st.Backups, _ = s.List()
	if st.Backups == nil {
		st.Backups = []Backup{}
	}
	return st
}

func (s *Service) nextRun(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), s.hour, s.minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// List returns the snapshots, newest first.
func (s *Service) List() ([]Backup, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "panel-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, s.readBackup(filepath.Join(s.dir, e.Name()), info))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func (s *Service) readBackup(path string, info os.FileInfo) Backup {
	b := Backup{Name: filepath.Base(path), Path: path, Size: info.Size(), CreatedAt: info.ModTime()}
	raw, err := os.ReadFile(path + ".json")
	if err != nil {
		return b
	}
	var m Manifest
	if json.Unmarshal(raw, &m) != nil {
		return b
	}
	b.SHA256, b.Schema, b.Version, b.Commit = m.SHA256, m.Schema, m.Version, m.Commit
	b.Integrity, b.AuthKeySHA256 = m.Integrity, m.AuthKeySHA256
	if !m.CreatedAt.IsZero() {
		b.CreatedAt = m.CreatedAt
	}
	return b
}

// Resolve maps a download name to a path under the backup directory. It never
// accepts a separator or a name that is not one of our snapshots.
func (s *Service) Resolve(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name != filepath.Base(name) ||
		strings.ContainsAny(name, "/\\\x00\r\n\"") {
		return "", fmt.Errorf("invalid backup name")
	}
	if !strings.HasPrefix(name, "panel-") || !strings.HasSuffix(name, ".db") {
		return "", fmt.Errorf("invalid backup name")
	}
	path := filepath.Join(s.dir, name)
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file")
	}
	return path, nil
}

// ErrBusy is returned when a manual backup overlaps the scheduled one.
var ErrBusy = errors.New("panel backup is already running")
