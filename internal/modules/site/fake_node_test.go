package site

// The node link fake lives apart from the store fakes so each test file stays
// inside the repository's 400-line budget.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"saopanel/internal/paths"
)

// fakeNode records the calls in order: a version has to be written down
// before the node is asked, and the node has to be asked before the version is
// committed.
type fakeNode struct {
	mu    sync.Mutex
	calls []string
	// confs records the configuration of each site.apply, in order.
	confs []string
	// applyErr makes site.apply fail.
	applyErr error
	// archiveErr makes site.archive fail.
	archiveErr error
	// unarchiveErr makes site.unarchive fail.
	unarchiveErr error
	// statErr makes site.stat fail, which is how "the node is offline" is
	// set up.
	statErr error
	// stat is what site.stat answers.
	stat statAnswer
	// dump is what site.read answers.
	dump string
	// applyBlock, when set, makes site.apply wait for it. It is how a test
	// holds a change inside the agent call, with the lock held, so the second
	// change is certainly refused rather than probably.
	applyBlock chan struct{}
	// certIssueErr and certRenewErr make the certificate tools fail.
	certIssueErr error
	certRenewErr error
	// certResult overrides the certificate metadata answer.
	certResult map[string]any
}

type statAnswer struct {
	Exists bool
	SHA256 string
	Size   int64
}

func (f *fakeNode) Call(_ context.Context, name string, args json.RawMessage) (string, json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
	switch name {
	case "site.read":
		raw, _ := json.Marshal(map[string]any{"ok": true, "dump": f.dump, "bin": "/usr/sbin/nginx"})
		return "n1", raw, nil
	case "site.stat":
		if f.statErr != nil {
			return "n1", nil, f.statErr
		}
		raw, _ := json.Marshal(map[string]any{
			"ok": true, "exists": f.stat.Exists, "sha256": f.stat.SHA256, "size": f.stat.Size,
		})
		return "n1", raw, nil
	case "site.apply":
		var req struct {
			ID   string `json:"id"`
			Conf string `json:"conf"`
			Root string `json:"root"`
		}
		_ = json.Unmarshal(args, &req)
		f.mu.Lock()
		f.confs = append(f.confs, req.Conf)
		f.mu.Unlock()
		if f.applyBlock != nil {
			<-f.applyBlock
		}
		if f.applyErr != nil {
			return "n1", nil, f.applyErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.archive":
		if f.archiveErr != nil {
			return "n1", nil, f.archiveErr
		}
		return "n1", json.RawMessage(`{"ok":true,"trash_path":"` + paths.SiteTrash() + `/blog.1.conf"}`), nil
	case "site.purgeTrash":
		return "n1", json.RawMessage(`{"ok":true,"purged":true}`), nil
	case "site.unarchive":
		if f.unarchiveErr != nil {
			return "n1", nil, f.unarchiveErr
		}
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.delete":
		return "n1", json.RawMessage(`{"ok":true}`), nil
	case "site.certIssue":
		return f.certCall(f.certIssueErr, args)
	case "site.certRenew":
		return f.certCall(f.certRenewErr, args)
	default:
		return "n1", nil, errors.New("unexpected tool " + name)
	}
}

func (f *fakeNode) certCall(err error, args json.RawMessage) (string, json.RawMessage, error) {
	if err != nil {
		return "n1", nil, err
	}
	return "n1", f.certAnswer(args), nil
}

func (f *fakeNode) certAnswer(args json.RawMessage) json.RawMessage {
	if f.certResult != nil {
		raw, _ := json.Marshal(f.certResult)
		return raw
	}
	var req struct {
		Domains []string `json:"domains"`
	}
	_ = json.Unmarshal(args, &req)
	raw, _ := json.Marshal(map[string]any{
		"ok":                 true,
		"primary_domain":     first(req.Domains),
		"domains":            req.Domains,
		"not_before":         time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
		"not_after":          time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"serial":             "abc123",
		"fingerprint_sha256": "f00d",
	})
	return raw
}

func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// count returns how many times a tool was called.
func (f *fakeNode) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

// order returns the calls that change the host, in order.
func (f *fakeNode) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, c := range f.calls {
		if c != "site.read" && c != "site.stat" {
			out = append(out, c)
		}
	}
	return out
}

// joined renders the call order as one string, for a failure message.
func (f *fakeNode) joined() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " ")
}
