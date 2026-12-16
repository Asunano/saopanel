package agentcore

// The job root is the installation root, not the agent's private state dir:
// DataDir is etc/agent, which the layout keeps 1770 root:saopanel so the panel
// can publish panel_ed25519.pub there. Handing jobs to a 0711 "etc/agent" is a
// P4 regression, and these tests pin both halves — where the job dir lands and
// what modes are left behind.

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

// TestJobDirLivesUnderRoot: with the real agent layout (DataDir=etc/agent,
// Root=/opt/saopanel) the per-run directory is <root>/jobs/<id>, never under
// etc/agent.
func TestJobDirLivesUnderRoot(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "etc", "agent")
	a := &Agent{opts: Options{DataDir: dataDir, Root: root}}

	if got, want := a.jobRoot(), filepath.Join(root, "jobs"); got != want {
		t.Fatalf("jobRoot = %q, want %q", got, want)
	}
	if got, want := a.jobDir("j_abc"), filepath.Join(root, "jobs", "j_abc"); got != want {
		t.Fatalf("jobDir = %q, want %q", got, want)
	}
	if strings.HasPrefix(a.jobDir("j_abc"), dataDir+string(filepath.Separator)) {
		t.Fatalf("jobDir landed under DataDir %q", dataDir)
	}
}

// TestJobRootFallsBackToDataDir: an agent with no Root (a bare agent install)
// keeps its jobs beside its own state instead of jumping to paths.Root().
func TestJobDirFallsBackToDataDir(t *testing.T) {
	state := t.TempDir()
	a := &Agent{opts: Options{DataDir: state}}
	if got, want := a.jobDir("j_abc"), filepath.Join(state, "jobs", "j_abc"); got != want {
		t.Fatalf("jobDir = %q, want %q", got, want)
	}
}

// TestJobDirCleansID: an id from a frame must not step out of the jobs root.
func TestJobDirCleansID(t *testing.T) {
	root := t.TempDir()
	a := &Agent{opts: Options{DataDir: filepath.Join(root, "etc", "agent"), Root: root}}
	got := a.jobDir("../../etc/agent")
	if want := filepath.Join(root, "jobs", "agent"); got != want {
		t.Fatalf("jobDir(../../etc/agent) = %q, want %q", got, want)
	}
}

// TestPrepareJobDirKeepsDataDirMode: preparing a job widens only <root>/jobs.
// etc/agent keeps 1770+sticky and the installation root keeps whatever the
// installer gave it.
func TestPrepareJobDirKeepsDataDirMode(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "etc", "agent")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("prepare etc/agent: %v", err)
	}
	if err := os.Chmod(dataDir, 0o1770|os.ModeSticky); err != nil {
		t.Fatalf("chmod etc/agent: %v", err)
	}
	rootBefore := statMode(t, root)

	a := &Agent{opts: Options{DataDir: dataDir, Root: root}}
	owner, err := a.prepareJobDir(a.jobRoot(), a.jobDir("j_1"), jobs.RunAsRoot)
	if err != nil {
		t.Fatalf("prepareJobDir: %v", err)
	}
	if owner != nil {
		t.Fatalf("owner = %+v, want nil for a root job", owner)
	}
	assertStickyDir(t, dataDir, 0o770)
	if got := statMode(t, root); got != rootBefore {
		t.Fatalf("installation root mode = %04o, want unchanged %04o", got, rootBefore)
	}
	assertMode(t, filepath.Join(root, "jobs"), 0o711)
	assertMode(t, a.jobDir("j_1"), 0o700)
}

// TestPrepareJobDirRepairsJobsMode: a jobs root left at 0700 (an interrupted
// install, an older agent) is reopened to 0711 so a job user can walk to its
// own directory.
func TestPrepareJobDirRepairsJobsMode(t *testing.T) {
	root := t.TempDir()
	jobsDir := filepath.Join(root, "jobs")
	if err := os.MkdirAll(jobsDir, 0o700); err != nil {
		t.Fatalf("prepare jobs root: %v", err)
	}
	a := &Agent{opts: Options{DataDir: filepath.Join(root, "etc", "agent"), Root: root}}
	if _, err := a.prepareJobDir(jobsDir, a.jobDir("j_1"), jobs.RunAsRoot); err != nil {
		t.Fatalf("prepareJobDir: %v", err)
	}
	assertMode(t, jobsDir, 0o711)
}

// TestPrepareJobDirHandsDirToRunAsUser: a job for another user gets the
// per-run dir and can traverse the jobs root, while etc/agent is untouched.
// The service account is the production case; "nobody" stands in on a test host
// that has no saopanel install.
func TestPrepareJobDirHandsDirToRunAsUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown needs root")
	}
	runAs := jobs.RunAsService
	if _, err := user.Lookup(runAs); err != nil {
		runAs = "nobody"
	}
	u, err := user.Lookup(runAs)
	if err != nil {
		t.Skipf("no unprivileged account to run as: %v", err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)

	root := t.TempDir()
	dataDir := filepath.Join(root, "etc", "agent")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("prepare etc/agent: %v", err)
	}
	if err := os.Chmod(dataDir, 0o1770|os.ModeSticky); err != nil {
		t.Fatalf("chmod etc/agent: %v", err)
	}

	a := &Agent{opts: Options{DataDir: dataDir, Root: root}}
	owner, err := a.prepareJobDir(a.jobRoot(), a.jobDir("j_2"), runAs)
	if err != nil {
		t.Fatalf("prepareJobDir: %v", err)
	}
	if owner == nil || owner.uid != uid || owner.gid != gid {
		t.Fatalf("owner = %+v, want uid=%d gid=%d", owner, uid, gid)
	}
	fi, err := os.Stat(a.jobDir("j_2"))
	if err != nil {
		t.Fatalf("stat job dir: %v", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no syscall.Stat_t for the job dir")
	}
	if int(st.Uid) != uid || int(st.Gid) != gid {
		t.Fatalf("job dir owner = %d:%d, want %d:%d", st.Uid, st.Gid, uid, gid)
	}
	assertMode(t, filepath.Join(root, "jobs"), 0o711)
	assertStickyDir(t, dataDir, 0o770)
}

// TestRunScopedJobUsesRootJobsDir is the wiring test: the run stops at the jobs
// root as soon as it is unusable, and the paths it names are under Root — not
// DataDir. A wrong wiring would silently chmod etc/agent and only fail later,
// when the scope starts.
func TestRunScopedJobUsesRootJobsDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "etc", "agent")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("prepare etc/agent: %v", err)
	}
	if err := os.Chmod(dataDir, 0o1770|os.ModeSticky); err != nil {
		t.Fatalf("chmod etc/agent: %v", err)
	}
	jobsDir := filepath.Join(root, "jobs")
	if err := os.WriteFile(jobsDir, []byte("not a dir"), 0o600); err != nil {
		t.Fatalf("block the jobs root: %v", err)
	}

	a := &Agent{opts: Options{DataDir: dataDir, Root: root}}
	res := a.runScopedJob(context.Background(), nil, protocol.JobRun{ID: "j_run", Kind: "appstore.start"})
	if res.Code != "scope_failed" {
		t.Fatalf("code = %q, want scope_failed", res.Code)
	}
	if !strings.Contains(res.Msg, jobsDir) {
		t.Fatalf("message = %q, want it to name %q", res.Msg, jobsDir)
	}
	assertStickyDir(t, dataDir, 0o770)
	if _, err := os.Stat(filepath.Join(dataDir, "jobs")); !os.IsNotExist(err) {
		t.Fatalf("DataDir/jobs exists (stat error %v): the job root was taken from DataDir", err)
	}
}

func statMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return fi.Mode().Perm()
}
