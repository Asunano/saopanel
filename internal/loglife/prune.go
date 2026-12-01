package loglife

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// archivePattern matches the suffix this package appends to rotated logs.
// Retention may delete only a name it can recognise; the active ".log" never
// matches. The naming contract is part of the on-disk format, so pruning must
// reuse this exact pattern rather than inventing a second grammar.
var archivePattern = regexp.MustCompile(`\.(\d{8}-\d{6})(\.\d+)?(\.gz)?$`)

// removeArchive is indirected so tests can force an unlink failure. The real
// permission path cannot be exercised portably: root bypasses DAC on Linux and
// Windows ignores the directory read-only attribute for child deletion.
var removeArchive = os.Remove

// pruneAll runs retention once per distinct base. Bases come from the active
// logs seen in the walk and from archives whose active log no longer exists;
// the map dedupes the two sources so a base is scanned only once.
func pruneAll(bases map[string]struct{}, policy configPolicy, now time.Time) (deleted, errs []string) {
	ordered := make([]string, 0, len(bases))
	for base := range bases {
		ordered = append(ordered, base)
	}
	sort.Strings(ordered)
	for _, base := range ordered {
		removed, pruneErrs := prune(base, policy, now)
		deleted = append(deleted, removed...)
		for _, err := range pruneErrs {
			errs = append(errs, err.Error())
		}
	}
	return deleted, errs
}

// prune keeps the newest keep_files archives for base and deletes the rest,
// plus anything older than max_age_days. A file is only removed after it is
// known to be non-empty and, when compressed, a readable gzip. Files that do
// not carry this package's timestamp suffix are never touched.
func prune(base string, policy configPolicy, now time.Time) ([]string, []error) {
	entries, err := os.ReadDir(filepath.Dir(base))
	if err != nil {
		return nil, nil
	}
	name := filepath.Base(base)
	var archives []archiveEntry
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), name+".") {
			continue
		}
		ts, ok := parseArchiveName(strings.TrimPrefix(e.Name(), name))
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		archives = append(archives, archiveEntry{path: filepath.Join(filepath.Dir(base), e.Name()), ts: ts, mod: info.ModTime()})
	}
	sort.Slice(archives, func(i, j int) bool { return archives[i].ts > archives[j].ts })
	cutoff := now.AddDate(0, 0, -policy.MaxAgeDays)
	var removed []string
	var errs []error
	for i, a := range archives {
		tooMany := i >= policy.KeepFiles
		tooOld := a.mod.Before(cutoff)
		if !tooMany && !tooOld {
			continue
		}
		if !archiveSafe(a.path) {
			continue
		}
		if err := removeArchive(a.path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("remove %s: %w", a.path, err))
			}
			continue
		}
		removed = append(removed, a.path)
	}
	return removed, errs
}

type archiveEntry struct {
	path string
	ts   string
	mod  time.Time
}

// archiveSafe refuses to delete an empty or unreadable archive. A .gz is
// opened as gzip; a raw rotated file just has to be non-empty.
func archiveSafe(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return false
	}
	if strings.HasSuffix(path, ".gz") {
		return verifyGzip(path) == nil
	}
	return true
}

// parseArchiveName accepts only a whole suffix ".YYYYMMDD-HHMMSS[.n][.gz]".
// Requiring the match to span the input keeps "app.log.bak.20260101-000000"
// from being mistaken for an archive of "app.log".
func parseArchiveName(trimmed string) (string, bool) {
	m := archivePattern.FindStringSubmatchIndex(trimmed)
	if m == nil || m[0] != 0 || m[1] != len(trimmed) {
		return "", false
	}
	return trimmed[m[2]:m[3]], true
}

// archiveBase strips the archive suffix from name and returns the base path.
// It lets retention find archives whose active log was already removed.
func archiveBase(path, name string) (string, bool) {
	loc := archivePattern.FindStringIndex(name)
	if loc == nil || loc[0] <= 0 || loc[1] != len(name) {
		return "", false
	}
	return filepath.Join(filepath.Dir(path), name[:loc[0]]), true
}

func isArchiveName(name string) bool {
	return archivePattern.MatchString(name)
}
