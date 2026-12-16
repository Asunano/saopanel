package jobrepo_test

// ActiveForTargetPrefix is the app family's gate: one app holds at most one job
// whichever action queued it, so the lookup matches the kind prefix and not one
// kind. These run against the real node schema and the injected clock, like the
// ActiveForTarget tests next door, because "oldest wins" and "the LIKE pattern
// is literal" are both facts about the SQL.

import (
	"context"
	"testing"

	"saopanel/internal/core/jobrepo"
)

func activePrefixOf(t *testing.T, r *jobrepo.Repo, prefix, target string) (jobrepo.Job, bool) {
	t.Helper()
	job, found, err := r.ActiveForTargetPrefix(context.Background(), prefix, target)
	if err != nil {
		t.Fatalf("ActiveForTargetPrefix(%q, %q): %v", prefix, target, err)
	}
	return job, found
}

// A start row holds the app against a prefix lookup: the caller asks "is
// anything in this family active for this app", not "is a start active".
func TestActiveForTargetPrefixMatchesAnyAction(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	mustCreate(t, r, jobrepo.Job{
		ID: "j_start", Kind: "appstore.start", Target: "nginx",
	})
	mustCreate(t, r, jobrepo.Job{
		ID: "j_probe", Kind: "probe", Target: "nginx",
	})

	job, found := activePrefixOf(t, r, "appstore.", "nginx")
	if !found {
		t.Fatal("the queued start is not active for the appstore. family")
	}
	if job.Kind != "appstore.start" {
		t.Fatalf("active = %+v, want the appstore.start row, not the probe", job)
	}
}

// Terminal rows are history. If a succeeded install held the app, it could
// never be started or upgraded again.
func TestActiveForTargetPrefixIgnoresTerminal(t *testing.T) {
	terminal := []jobrepo.Status{
		jobrepo.StatusSucceeded, jobrepo.StatusFailed,
		jobrepo.StatusCanceled, jobrepo.StatusTimeout, jobrepo.StatusInterrupted,
	}
	for _, status := range terminal {
		t.Run(string(status), func(t *testing.T) {
			r, _, _ := newRepo(t, "n_test")
			mustCreate(t, r, jobrepo.Job{
				ID: "j_done", Kind: "appstore.install",
				Target: "nginx", Status: status,
			})
			if job, found := activePrefixOf(t, r, "appstore.", "nginx"); found {
				t.Fatalf("%s row %+v still holds the app", status, job)
			}
		})
	}
}

// The gate is per target: an install of redis must not answer for nginx, and an
// app with no rows at all is free.
func TestActiveForTargetPrefixScopesTarget(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	mustCreate(t, r, jobrepo.Job{
		ID: "j_install", Kind: "appstore.install", Target: "redis",
	})

	if job, found := activePrefixOf(t, r, "appstore.", "nginx"); found {
		t.Fatalf("install of redis answered for nginx: %+v", job)
	}
	if job, found := activePrefixOf(t, r, "appstore.", "REDIS"); found {
		t.Fatalf("target is not case folded: %+v", job)
	}
	if _, found := activePrefixOf(t, r, "appstore.", "redis"); !found {
		t.Fatal("the queued install is not active for its own app")
	}
}

// The prefix is literal. A caller's "app%" must not turn into "every kind":
// LIKE's wildcards are escaped, so only a kind that really starts with the
// characters matches.
func TestActiveForTargetPrefixEscapesWildcards(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	mustCreate(t, r, jobrepo.Job{
		ID: "j_install", Kind: "appstore.install", Target: "nginx",
	})

	for _, prefix := range []string{"app%", "appst_re.", "__appstore."} {
		if job, found := activePrefixOf(t, r, prefix, "nginx"); found {
			t.Fatalf("prefix %q matched %+v; wildcards are not escaped", prefix, job)
		}
	}
}

// The escape character itself is matchable: a backslash in a prefix is that
// character, not the start of an escape sequence that swallows the next byte.
func TestActiveForTargetPrefixMatchesLiteralBackslash(t *testing.T) {
	r, _, _ := newRepo(t, "n_test")
	mustCreate(t, r, jobrepo.Job{ID: "j_bs", Kind: `app\one`, Target: "nginx"})

	job, found := activePrefixOf(t, r, `app\`, "nginx")
	if !found || job.ID != "j_bs" {
		t.Fatalf("prefix %q = %+v (found %v), want the backslash kind", `app\`, job, found)
	}
}
