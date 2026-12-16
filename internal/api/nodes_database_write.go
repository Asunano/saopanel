package api

// P4d: the database write surface. The reads are the generic agent read proxy
// (nodes_proxy.go) with "database" in agentReadKinds; this file owns the seven
// mutations, so a registration, an update, a removal or a backup can never turn
// into a buffered read or mint an approval for a path the agent does not serve.
//
// The agent checks the approval tool and risk class against its own route, so
// the shapes here are exact: registering or updating a server and creating a
// database are database.write (write); removing a server or a database is
// database.delete (destructive); creating a backup is database.backup (write)
// and removing one is database.backup.delete (destructive). Everything else
// under /v1/database is a 405, never a forward for the agent to reject.
//
// Every write except the two creates is conditional: the agent's precondition
// reads If-Match, which the write header whitelist forwards untouched, so the
// agent's 428, 412 or 409 reaches the browser as it wrote it, for the same
// validator the browser read. A destructive route repeats its target as confirm;
// the panel accepts it in the body (where the approval hash covers the bytes) or
// in the query (where the hash covers the request target), forwards both
// untouched and leaves the comparison to the agent.

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	// agentDatabaseBase is the agent domain root shared by the reads and the
	// seven writes.
	agentDatabaseBase = "/v1/database"
	// agentDatabaseServers is the server collection and the prefix of one
	// server's child database collection.
	agentDatabaseServers = agentDatabaseBase + "/servers"
	// agentDatabaseDatabases is the flat database collection: a database id is
	// unique on the node, so its removal and its backup collection address it
	// here rather than under its parent server.
	agentDatabaseDatabases = agentDatabaseBase + "/databases"
	// agentDatabaseBackups is the flat backup collection; one backup's removal
	// is DELETE /v1/database/backups/{id}.
	agentDatabaseBackups = agentDatabaseBase + "/backups"

	// The approval ids the agent's route table names for this surface. The
	// claims must repeat them verbatim, so each is spelled once here.
	agentDatabaseWriteTool        = "database.write"
	agentDatabaseDeleteTool       = "database.delete"
	agentDatabaseBackupTool       = "database.backup"
	agentDatabaseBackupDeleteTool = "database.backup.delete"
	// P9-2 M-4: export queues a dump (write); import applies an uploaded file
	// over live schema content (destructive).
	agentDatabaseExportTool = "database.export"
	agentDatabaseImportTool = "database.import"

	// The three collection segments the table accepts. They are also the action
	// words of the nested routes, so one constant each keeps the path builder
	// and the parser in step.
	agentDatabaseServersSegment   = "servers"
	agentDatabaseDatabasesSegment = "databases"
	agentDatabaseBackupsSegment   = "backups"
	// P9-2 M-4 action words under one server or one database.
	agentDatabaseExportSegment = "export"
	agentDatabaseImportSegment = "import"
)

// agentDatabaseWrite is one allowed mutation: the tool the signed approval names
// and the risk class the agent checks it against.
type agentDatabaseWrite struct{ tool, risk string }

// The four routes by tool and class. A route that rewrites a row is write; one
// that removes a row or its archive is destructive.
var (
	agentDatabaseServerWrite = agentDatabaseWrite{
		tool: agentDatabaseWriteTool, risk: bff.ApprovalRiskWrite,
	}
	agentDatabaseDelete = agentDatabaseWrite{
		tool: agentDatabaseDeleteTool, risk: bff.ApprovalRiskDestructive,
	}
	agentDatabaseBackupWrite = agentDatabaseWrite{
		tool: agentDatabaseBackupTool, risk: bff.ApprovalRiskWrite,
	}
	agentDatabaseBackupDelete = agentDatabaseWrite{
		tool: agentDatabaseBackupDeleteTool, risk: bff.ApprovalRiskDestructive,
	}
	agentDatabaseExport = agentDatabaseWrite{
		tool: agentDatabaseExportTool, risk: bff.ApprovalRiskWrite,
	}
	agentDatabaseImport = agentDatabaseWrite{
		tool: agentDatabaseImportTool, risk: bff.ApprovalRiskDestructive,
	}
)

// handleAgentDatabaseWrite proxies the seven database mutations. Node
// resolution and failure mapping are the read proxy's; this adds the exact
// route table, the 4 MiB body bound and the approval the agent's route expects.
//
// The body is buffered on every route, DELETE included: a destructive route may
// carry its confirm field there, and the approval hash binds exactly those
// bytes.
func (o Options) handleAgentDatabaseWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentDatabaseWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented database write endpoints are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentDatabaseWritePath rebuilds the agent route from the panel wildcard and
// accepts nothing else. The three collections have five shapes: POST on the
// server collection, PUT or DELETE on one server, POST on one server's database
// collection, DELETE on one database and POST on one database's backup
// collection, plus DELETE on one backup. A trailing slash, an empty or dot
// segment, a deeper path or any other method names no agent route, so it is a
// 405 before an approval exists.
func agentDatabaseWritePath(r *http.Request) (string, agentDatabaseWrite, bool) {
	segs := strings.Split(chi.URLParam(r, "*"), "/")
	for _, seg := range segs {
		if seg == "" {
			return "", agentDatabaseWrite{}, false
		}
	}
	switch segs[0] {
	case agentDatabaseServersSegment:
		return agentDatabaseServerWritePath(r, segs)
	case agentDatabaseDatabasesSegment:
		return agentDatabaseDatabaseWritePath(r, segs)
	case agentDatabaseBackupsSegment:
		return agentDatabaseBackupWritePath(r, segs)
	default:
		return "", agentDatabaseWrite{}, false
	}
}

// agentDatabaseServerWritePath owns the three shapes under /v1/database/servers:
// POST on the collection, PUT or DELETE on one server, and POST on one server's
// database collection. A server delete carries database.delete; the other two
// write one row.
func agentDatabaseServerWritePath(r *http.Request, segs []string) (string, agentDatabaseWrite, bool) {
	switch {
	case len(segs) == 1 && r.Method == http.MethodPost:
		return agentDatabaseServers, agentDatabaseServerWrite, true
	case len(segs) == 2 && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		route := agentDatabaseServerWrite
		if r.Method == http.MethodDelete {
			route = agentDatabaseDelete
		}
		return agentDatabaseServers + "/" + id, route, true
	case len(segs) == 3 && r.Method == http.MethodPost &&
		segs[2] == agentDatabaseDatabasesSegment:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseServers + "/" + id + "/" + agentDatabaseDatabasesSegment,
			agentDatabaseServerWrite, true
	case len(segs) == 3 && r.Method == http.MethodPost && segs[2] == agentDatabaseExportSegment:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseServers + "/" + id + "/" + agentDatabaseExportSegment,
			agentDatabaseExport, true
	default:
		return "", agentDatabaseWrite{}, false
	}
}

// agentDatabaseDatabaseWritePath owns the two shapes under
// /v1/database/databases: DELETE on one database (database.delete) and POST on
// its backup collection (database.backup). A backup delete addresses the flat
// backup collection instead, so it is not a shape here.
func agentDatabaseDatabaseWritePath(r *http.Request, segs []string) (string, agentDatabaseWrite, bool) {
	switch {
	case len(segs) == 2 && r.Method == http.MethodDelete:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseDatabases + "/" + id, agentDatabaseDelete, true
	case len(segs) == 3 && r.Method == http.MethodPost &&
		segs[2] == agentDatabaseBackupsSegment:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseDatabases + "/" + id + "/" + agentDatabaseBackupsSegment,
			agentDatabaseBackupWrite, true
	case len(segs) == 3 && r.Method == http.MethodPost && segs[2] == agentDatabaseExportSegment:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseDatabases + "/" + id + "/" + agentDatabaseExportSegment,
			agentDatabaseExport, true
	case len(segs) == 3 && r.Method == http.MethodPost && segs[2] == agentDatabaseImportSegment:
		id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
		if !ok {
			return "", agentDatabaseWrite{}, false
		}
		return agentDatabaseDatabases + "/" + id + "/" + agentDatabaseImportSegment,
			agentDatabaseImport, true
	default:
		return "", agentDatabaseWrite{}, false
	}
}

// agentDatabaseBackupWritePath owns the one shape under /v1/database/backups:
// DELETE on one backup, the archive's own destructive token.
func agentDatabaseBackupWritePath(r *http.Request, segs []string) (string, agentDatabaseWrite, bool) {
	if len(segs) != 2 || r.Method != http.MethodDelete {
		return "", agentDatabaseWrite{}, false
	}
	id, ok := agentDatabaseID(segs[1], r.URL.RawPath != "")
	if !ok {
		return "", agentDatabaseWrite{}, false
	}
	return agentDatabaseBackups + "/" + id, agentDatabaseBackupDelete, true
}

// agentDatabaseID decodes the one path segment naming a server, database or
// backup. chi hands back the request's own escaping when RawPath is set (a %2F,
// a %3A), so unescaping only in that case decodes exactly once and the BFF
// escapes the path again. A decoded slash would name two segments, a
// backslash, query or fragment byte would build a different agent target, and a
// dot segment would let the agent walk a parent path; all are refused before an
// approval is minted. The id's own alphabet stays the agent's rule: it answers
// 404 there, so the panel does not restate it.
func agentDatabaseID(segment string, escaped bool) (string, bool) {
	id := segment
	if escaped {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return "", false
		}
		id = decoded
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\?#") {
		return "", false
	}
	return id, true
}
