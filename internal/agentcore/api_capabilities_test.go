package agentcore

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// fetchCapabilities is the one GET the three assertions below share: the
// document is stable for one node/build, so decoding it once per test is enough
// and keeps every test inside the architecture budget.
func fetchCapabilities(t *testing.T) (agentapi.Capabilities, *httptest.ResponseRecorder) {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathCapabilities, apiTestToken, "req_caps_0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	return dataAs[agentapi.Capabilities](t, envelopeOf(t, rec)), rec
}

func TestAPICapabilities(t *testing.T) {
	caps, rec := fetchCapabilities(t)
	if caps.NodeID != "n_test" || caps.AgentVersion != "0.2.0" || caps.APIVersion != "v1" {
		t.Fatalf("identity = %+v", caps)
	}
	if caps.ProtocolVersion != protocol.Version {
		t.Fatalf("protocol_version = %d", caps.ProtocolVersion)
	}
	wantETag := `"caps:n_test:0.2.0"`
	if caps.ETag != wantETag || rec.Header().Get("ETag") != wantETag {
		t.Fatalf("etag field = %q, header = %q, want %q", caps.ETag, rec.Header().Get("ETag"), wantETag)
	}
	// Ed25519 covers both approvals and read-only client JWTs; the static
	// token remains the local break-glass credential.
	if len(caps.Auth.Algorithms) != 1 || caps.Auth.Algorithms[0] != "ed25519" ||
		!caps.Auth.Approval || !caps.Auth.StaticToken || caps.Auth.MTLS {
		t.Fatalf("auth = %+v", caps.Auth)
	}
	if caps.Clients != (agentapi.ClientPolicy{MaxClients: 3, WriteClients: 1, MultiClient: true}) {
		t.Fatalf("clients = %+v", caps.Clients)
	}
	if caps.LegacyTools == nil || caps.Deprecated == nil {
		t.Fatal("legacy_tools/deprecated must be empty arrays, not null")
	}
}

func TestAPICapabilitiesDomains(t *testing.T) {
	caps, _ := fetchCapabilities(t)
	if agentapi.DomainSystem != "system" {
		t.Fatalf("DomainSystem = %q, want system", agentapi.DomainSystem)
	}
	if len(caps.Domains) != 14 {
		t.Fatalf("domains = %v, want the 12 read domains plus terminal", caps.Domains)
	}
	for name, w := range wantCapabilityDomains() {
		dom, ok := caps.Domains[name]
		if !ok {
			t.Fatalf("domain %q is missing", name)
		}
		wantRead := name != agentapi.DomainTerminal
		if dom.Read != wantRead || dom.Write != w.write || dom.LongTasks || dom.Approval != w.approval {
			t.Fatalf("domain %q = %+v", name, dom)
		}
		// Nil is a failure: the field must be [] on the wire, not null.
		if dom.Streaming == nil || !slices.Equal(dom.Streaming, w.streaming) {
			t.Fatalf("domain %q streaming = %v, want %v", name, dom.Streaming, w.streaming)
		}
		if !slices.Equal(dom.Features, w.features) {
			t.Fatalf("domain %q features = %v, want %v", name, dom.Features, w.features)
		}
	}
}

// wantCapability is the expected shape of one Capabilities.Domains entry.
type wantCapability struct {
	write     bool
	features  []string
	streaming []string
	approval  string
}

// wantCapabilityDomains is the expected document. files, sites, system,
// docker, security and appstore are the approval-gated writing
// domains, so all six publish required_for_write; jobs is also a writing
// domain but publishes none because its single write — cancel — is the §4.7
// stop-loss exception. host and logs are read-only and need no approval;
// appstore lists the two P4b-2 ledger reads (list, get), the read-only P4b-3
// index status (index), the P4b-4 index refresh and the six P4b-3 lifecycle
// actions, all of which but the refresh answer 202 with a job. Claiming a
// feature the agent cannot serve would enable a dead page in the panel, so
// sites lists exactly the
// routes P3a/P3b/P3d serve — probe included, which is read semantics but still a
// route of the domain. system lists the five P4a-5 routes by their four feature
// words; kill is destructive but the domain still publishes required_for_write.
// redis lists only its three read routes: P9-2 removed the key delete and the
// RDB backup, so the domain writes nothing and needs no approval. security lists
// the six P4a-9
// routes; plan, SSH dry-run and undo need no approval, but the domain has one
// mode and its schedule/apply writes do.
func wantCapabilityDomains() map[string]wantCapability {
	return map[string]wantCapability{
		agentapi.DomainHost: {
			features:  []string{"metrics"},
			streaming: []string{},
			approval:  agentapi.ApprovalNone,
		},
		agentapi.DomainJobs: {
			write:     true,
			features:  []string{"list", "get", "logs", "cancel"},
			streaming: []string{},
			approval:  agentapi.ApprovalNone,
		},
		agentapi.DomainAppstore: appstoreWantCapability(),
		agentapi.DomainCron:     cronWantCapability(),
		agentapi.DomainDatabase: databaseWantCapability(),
		agentapi.DomainSystem: {
			write:     true,
			features:  []string{"services", "service", "processes", "kill"},
			streaming: []string{},
			approval:  agentapi.ApprovalRequiredForWrite,
		},
		agentapi.DomainRedis: {
			write:     true,
			features:  []string{"status", "keys", "value", "write", "delete", "expire", "flush", "backups"},
			streaming: []string{},
			approval:  agentapi.ApprovalRequiredForWrite,
		},
		agentapi.DomainDocker:   dockerWantCapability(),
		agentapi.DomainSecurity: securityWantCapability(),
		agentapi.DomainFirewall: {
			write: true,
			features: []string{"inventory", "capabilities", "rules.add", "rules.delete",
				"rules.firewalld", "rules.nftables",
				"forwards.add", "forwards.delete", "forwards.nftables", "persist", "persist.status", "enable",
				"disable", "ping", "export", "import", "import.preview", "scan", "sync",
				"backend.switch", "takeover", "takeover.preview"},
			streaming: []string{},
			approval:  agentapi.ApprovalRequiredForWrite,
		},
		agentapi.DomainSites: sitesWantCapability(),
		agentapi.DomainFiles: {
			write: true,
			features: []string{"roots", "list", "stat", "properties", "content", "search",
				"write", "touch", "mkdir", "rename", "copy", "move", "chmod", "delete",
				"delete.batch", "trash", "restore",
				"upload", "upload.chunked", "download", "compress", "extract"},
			streaming: []string{},
			approval:  agentapi.ApprovalRequiredForWrite,
		},
		agentapi.DomainLogs: logsWantCapability(),
		agentapi.DomainTerminal: {
			write:     true,
			features:  []string{"ticket", "websocket"},
			streaming: []string{"terminal"},
			approval:  agentapi.ApprovalRequiredForWrite,
		},
	}
}

// dockerWantCapability is the P4a-7 entry: the container reads and actions, the
// P4a-7b image/network/volume routes and the P4a-7c compose file routes. It
// stays a helper so the expected document fits the function budget.
func dockerWantCapability() wantCapability {
	return wantCapability{
		write: true,
		features: []string{"status", "containers", "inspect", "logs", "logs.follow", "stats",
			"start", "stop", "restart", "rename", "remove",
			"images", "image.remove", "image.prune", "image.pull",
			"networks", "network.create", "network.remove",
			"volumes", "volume.create", "volume.remove",
			"compose", "compose.file", "compose.save", "compose.apply", "compose.down",
			"compose.logs"},
		streaming: []string{"sse"},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// appstoreWantCapability is the P4b entry: the P4b-2 reads, the installable
// catalogue, the P4b-3 index status read, the P4b-4 signed-index refresh and
// the six lifecycle actions. It stays a helper so the expected document fits
// the function budget.
func appstoreWantCapability() wantCapability {
	return wantCapability{
		write: true,
		features: []string{"list", "get", "index", "index.refresh", "catalog",
			"install", "upgrade", "start", "stop", "reload", "uninstall"},
		streaming: []string{},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// cronWantCapability is the P4c entry: the two reads and the seven writes.
func cronWantCapability() wantCapability {
	return wantCapability{
		write:     true,
		features:  []string{"tasks", "task", "create", "update", "delete", "enable", "disable", "run", "runs"},
		streaming: []string{},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// databaseWantCapability is the P4d entry: the server, schema and backup reads
// plus the P4d-3 writes. Every write is approval-gated, so the one approval mode
// is required_for_write even though the two deletes are destructive.
func databaseWantCapability() wantCapability {
	return wantCapability{
		write: true,
		features: []string{"servers", "server", "databases", "database", "backups", "backup",
			"users", "grants", "password",
			"create", "update", "delete", "backup.create", "backup.delete"},
		streaming: []string{},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// logsWantCapability is the P2a log-reader entry: the only streaming domain.
func logsWantCapability() wantCapability {
	return wantCapability{
		features:  []string{"sources", "tail", "query", "summary", "errors", "audit"},
		streaming: []string{"sse"},
		approval:  agentapi.ApprovalNone,
	}
}

// securityWantCapability is the P4a-9 security entry; it stays a helper so the
// expected document fits the function budget.
func securityWantCapability() wantCapability {
	return wantCapability{
		write: true,
		features: []string{"firewall", "firewall.plan", "firewall.schedule",
			"firewall.get", "firewall.undo", "ssh"},
		streaming: []string{},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// sitesWantCapability is the P3 entry; it stays a helper so the expected
// document fits the function budget.
func sitesWantCapability() wantCapability {
	return wantCapability{
		write: true,
		features: []string{"list", "get", "versions", "version", "certificates",
			"backups", "trash", "databases", "database.bind", "database.unbind",
			"create", "update", "delete", "restore", "probe"},
		streaming: []string{},
		approval:  agentapi.ApprovalRequiredForWrite,
	}
}

func TestAPICapabilitiesLimits(t *testing.T) {
	caps, _ := fetchCapabilities(t)
	want := agentapi.Limits{
		MaxRequestBytes:      1 << 20,
		MaxJSONResponseBytes: 4 << 20,
		MaxConcurrentJobs:    4,
		MaxBatchConcurrency:  3,
		MaxFileReadBytes:     4 << 20,
		MaxFileWriteBytes:    4 << 20,
		MaxListEntries:       1000,
		MaxLogLines:          2000,
		MaxLogBytes:          4 << 20,
		MaxLogStreams:        4,
	}
	if caps.Limits != want {
		t.Fatalf("limits = %+v, want %+v", caps.Limits, want)
	}
	// The published read and write bounds must be the handlers' own: a copy
	// that drifts tells the panel to request what the agent will reject.
	if caps.Limits.MaxFileReadBytes != fileContentMaxBytes ||
		caps.Limits.MaxFileWriteBytes != maxFileWriteBytes ||
		caps.Limits.MaxListEntries != fileListMaxLimit ||
		caps.Limits.MaxLogLines != logTailMaxLines {
		t.Fatalf("limits drifted from handler constants: %+v", caps.Limits)
	}
}

func TestAPICapabilitiesNotModified(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	etag := `"caps:n_test:0.2.0"`
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		t.Run(inm, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, apiPathCapabilities, nil)
			req.Header.Set("Authorization", "Bearer "+apiTestToken)
			req.Header.Set("If-None-Match", inm)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified {
				t.Fatalf("status = %d, want 304", rec.Code)
			}
			if rec.Body.Len() != 0 {
				t.Fatalf("304 must have no body, got %q", rec.Body.String())
			}
			if got := rec.Header().Get("ETag"); got != etag {
				t.Fatalf("ETag = %q on 304", got)
			}
		})
	}
	// A stale validator must still get the document.
	req := httptest.NewRequest(http.MethodGet, apiPathCapabilities, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("If-None-Match", `"caps:n_test:0.1.0"`)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
