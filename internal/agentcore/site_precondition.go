package agentcore

// P3b: the request-side preconditions of the site write surface (agent-api
// §7.2, §7.3, §4.7). Nothing here is wired to a route yet: P3b-3..6 call these
// helpers from the site write handlers, so they work on an *http.Request plus
// the values the handler already read (the current version, the decoded
// expected_version, the existence of the create target). That keeps the gate
// testable without a server, a database or an approval token, and it keeps the
// ordering rule in one place: a write either names the version it started from
// or is refused.
//
// The layer is deliberately strict. A weak ETag, a comma-separated list, a bare
// "*" on an existing resource and an unquoted value are all 422, never "no
// precondition": the moment one of them is accepted the endpoint degrades to
// last-write-wins (§7.2). "*" is only meaningful on create, where
// RequireSiteCreatePrecondition owns it.
//
// The destructive confirm lives here too. It is the same kind of claim — the
// request must name the resource it acts on — and the verifier only hooks it
// in (api_approval.go); the mapping from a tool and a route to that id is the
// §3.7 route table, which is this file's business, not the token's.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Stable codes of this layer (§5.4). They are the strings the rest of the API
// already answers, so a client needs no new mapping for a site write.
const (
	codePreconditionRequired = "precondition_required"
	codeVersionConflict      = "version_conflict"
	codeAlreadyExists        = "already_exists"
)

// siteETagKind is the kind prefix of a site ETag (§7.1). Only this kind parses:
// a certificate or backup ETag names another resource and can never be a valid
// If-Match for a site row.
const siteETagKind = "site"

// siteTrashSegment is the route word of the trash shelf. It is matched before
// "{id}" because "trash" names a collection and no site may shadow it.
const siteTrashSegment = "trash"

// siteResource is the §5.4 details.resource name of a site.
func siteResource(id string) string { return siteETagKind + ":" + id }

// parseSiteETag parses exactly one strong site ETag: "<kind>:<id>:<version>"
// inside double quotes, with a lowercase kind, a valid site id and a positive
// canonical version. Weak validators ("W/..."), unquoted values, extra segments
// and trailing garbage all fail; the caller answers 422 instead of guessing a
// version, because a guessed version is a lost update.
func parseSiteETag(v string) (id string, rv int, ok bool) {
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return "", 0, false
	}
	parts := strings.Split(v[1:len(v)-1], ":")
	if len(parts) != 3 || parts[0] != siteETagKind || !validSiteID(parts[1]) {
		return "", 0, false
	}
	rv, err := strconv.Atoi(parts[2])
	// Canonical only: an ETag is compared as text on the client side, so "07"
	// or "+7" must not silently become version 7 here.
	if err != nil || rv <= 0 || strconv.Itoa(rv) != parts[2] {
		return "", 0, false
	}
	return parts[1], rv, true
}

// ParseSiteIfMatch parses the If-Match header of a versioned site write.
//
// present reports whether the request carried the header at all; ok reports
// whether it is usable. The contract is one strong ETag of this surface, so a
// blank header is absent, and a weak, comma-separated, "*" or otherwise
// malformed value is present-but-invalid — the caller answers 422 and never
// falls back to "no precondition". rv is only meaningful when ok is true.
func ParseSiteIfMatch(header string) (rv int, present, ok bool) {
	v := strings.TrimSpace(header)
	if v == "" {
		return 0, false, false
	}
	_, rv, ok = parseSiteETag(v)
	return rv, true, ok
}

// SitePreconditionTarget is the current state of the site one write names: the
// id its ETag carries and the resource_version the row is at (§7.1). The
// handler reads both in the same transaction as the write, so the comparison
// cannot race the row it protects.
type SitePreconditionTarget struct {
	ID      string
	Version int
}

func (t SitePreconditionTarget) valid() bool { return t.ID != "" && t.Version > 0 }

// RequireSitePrecondition enforces §7.2 for a write to an existing site: the
// request must carry If-Match or the body's expected_version, both must name
// the same version when both are present, and that version must be the current
// one. It answers the response itself and reports false on every failure, so a
// handler reads as "if !RequireSitePrecondition(...) { return }".
//
// expectedVersion is the expected_version decoded from the request body, or nil
// when the field was absent: each endpoint decodes its own typed body, and this
// helper must not read it a second time (the approval gate hashes the raw
// bytes).
func RequireSitePrecondition(w http.ResponseWriter, r *http.Request,
	target SitePreconditionTarget, expectedVersion *int, rid string) bool {
	if !target.valid() {
		// A caller bug: without a current version there is nothing to compare,
		// and answering 200 would turn the gate off.
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"the site precondition has no current version", rid)
		return false
	}
	values := r.Header.Values("If-Match")
	if len(values) > 1 {
		// Two field lines are a list as much as one comma-separated line:
		// RFC 7232 combines them, and a list is what §7.2 refuses.
		return writeSitePreconditionInvalid(w, target, rid, "if_match_invalid",
			"If-Match must be a single header", nil)
	}
	raw := ""
	if len(values) == 1 {
		raw = strings.TrimSpace(values[0])
	}
	headerRV, present, headerOK := ParseSiteIfMatch(raw)
	if present && !headerOK {
		return writeSitePreconditionInvalid(w, target, rid, "if_match_invalid",
			`If-Match must be exactly one strong site ETag such as "site:blog:7"`,
			nil)
	}
	if present && !etagNames(raw, target.ID) {
		return writeSitePreconditionInvalid(w, target, rid, "if_match_resource_mismatch",
			"If-Match names another resource", nil)
	}
	if expectedVersion != nil && *expectedVersion <= 0 {
		return writeSitePreconditionInvalid(w, target, rid, "expected_version_invalid",
			"expected_version must be a positive integer",
			map[string]any{"field": "expected_version"})
	}
	if present && expectedVersion != nil && *expectedVersion != headerRV {
		return writeSitePreconditionInvalid(w, target, rid, "expected_version_mismatch",
			"If-Match and expected_version name different versions",
			map[string]any{"expected_version": *expectedVersion, "if_match_version": headerRV})
	}
	switch {
	case present:
		return siteVersionMatches(w, target, headerRV, rid)
	case expectedVersion != nil:
		return siteVersionMatches(w, target, *expectedVersion, rid)
	default:
		writeAPIErrorDetails(w, http.StatusPreconditionRequired, codePreconditionRequired,
			"this write must carry If-Match or expected_version", rid,
			map[string]any{"resource": siteResource(target.ID), "method": r.Method})
		return false
	}
}

// writeSitePreconditionInvalid answers one 422 args_invalid and always reports
// false, so the caller can `return writeSitePreconditionInvalid(...)`.
func writeSitePreconditionInvalid(w http.ResponseWriter, target SitePreconditionTarget,
	rid, reason, msg string, extra map[string]any) bool {
	details := map[string]any{"resource": siteResource(target.ID), "reason": reason}
	for k, v := range extra {
		details[k] = v
	}
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid, details)
	return false
}

// etagNames reports whether raw is a strong ETag of id. It runs only after
// ParseSiteIfMatch accepted raw, so the re-parse cannot fail here; the id check
// is what stops another site's valid ETag from authorising this row.
func etagNames(raw, id string) bool {
	got, _, ok := parseSiteETag(raw)
	return ok && got == id
}

// siteVersionMatches is the 200/409 decision of §7.3: the named version lets
// the write through, anything else answers 409 with the version the row is
// actually at, so the panel can show the difference instead of retrying. The
// details are the contract (§5.4): resource, both versions and the current
// ETag; the full current resource is P3b-3's addition.
func siteVersionMatches(w http.ResponseWriter, target SitePreconditionTarget,
	want int, rid string) bool {
	if want == target.Version {
		return true
	}
	writeAPIErrorDetails(w, http.StatusConflict, codeVersionConflict,
		fmt.Sprintf("site %s is at version %d, expected %d", target.ID, target.Version, want), rid,
		map[string]any{
			"resource":         siteResource(target.ID),
			"expected_version": want,
			"current_version":  target.Version,
			"current_etag":     siteETag(target.ID, target.Version),
		})
	return false
}

// RequireSiteCreatePrecondition enforces the create guard of §7.2: a PUT that
// asserts "this id is free" says so with If-None-Match: *, and an id that is
// already taken is 409 already_exists rather than an overwrite. exists is the
// handler's read of the target id in the same transaction as the insert.
func RequireSiteCreatePrecondition(w http.ResponseWriter, r *http.Request,
	id string, exists bool, rid string) bool {
	guard := r.Header.Values("If-None-Match")
	if len(guard) != 1 || strings.TrimSpace(guard[0]) != "*" {
		writeAPIErrorDetails(w, http.StatusPreconditionRequired, codePreconditionRequired,
			"creating a site needs If-None-Match: *", rid,
			map[string]any{"resource": siteResource(id), "method": r.Method,
				"hint": "create through POST /v1/sites, or GET the id first"})
		return false
	}
	if exists {
		writeAPIErrorDetails(w, http.StatusConflict, codeAlreadyExists,
			"a site with this id already exists", rid,
			map[string]any{"resource": siteResource(id)})
		return false
	}
	return true
}

// requireConfirm enforces §4.7 for a destructive call: the body must carry a
// confirm field equal to the id the route targets. confirm travels in the body
// and never in a header, so it is covered by args_hash; it is checked before the
// token is consumed, so a client that mistyped the id keeps its one-shot token.
func requireConfirm(w http.ResponseWriter, r *http.Request, tool string, body []byte, rid string) bool {
	target, ok := confirmTarget(tool, r)
	if !ok {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target id to confirm")
	}
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
		return writeConfirmError(w, rid, "confirm_required",
			`a destructive call must repeat the target id in the body's "confirm" field`)
	}
	if *payload.Confirm != target {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the target of this call")
	}
	return true
}

// writeConfirmError answers §4.7's two failures as 422 args_invalid with a
// machine-readable reason: a wrong confirm is a malformed request, not a
// rejected approval, and it must not consume the token.
func writeConfirmError(w http.ResponseWriter, rid, reason, msg string) bool {
	writeAPIErrorDetails(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid,
		map[string]any{"field": "confirm", "reason": reason})
	return false
}

// confirmTarget derives the id a destructive call must confirm from the route
// shape, never from the caller's claim: §3.7 fixes it per endpoint, and taking
// it from the path is what makes "confirm the wrong thing" detectable. A path
// this table cannot map answers 422, never "any non-empty confirm".
func confirmTarget(tool string, r *http.Request) (string, bool) {
	switch tool {
	case apiToolSitesDelete:
		return siteDeleteConfirmTarget(r.URL.Path)
	case apiToolSitesBackupRestore:
		return siteBackupRestoreConfirmTarget(r.URL.Path)
	}
	return "", false
}

// siteBackupRestoreConfirmTarget maps the one route that carries
// sites.backup.restore: POST /v1/sites/{id}/backups/{backup_id}/restore confirms
// the backup id, which is the segment before the action word.
func siteBackupRestoreConfirmTarget(p string) (string, bool) {
	segs, ok := sitePathSegments(p)
	if !ok || !validSiteSegments(segs) {
		return "", false
	}
	if len(segs) != 4 || segs[0] == siteTrashSegment || segs[1] != siteRouteBackups ||
		segs[3] != siteRouteRestore {
		return "", false
	}
	return segs[2], true
}

// siteDeleteConfirmTarget maps the two routes that carry sites.delete:
// DELETE /v1/sites/{id} confirms the site id, and DELETE /v1/sites/trash/{id}
// confirms the trash id. Any other shape belongs to a different endpoint, whose
// target is not the one this tool names.
func siteDeleteConfirmTarget(p string) (string, bool) {
	segs, ok := sitePathSegments(p)
	if !ok || !validSiteSegments(segs) {
		return "", false
	}
	if segs[0] == siteTrashSegment {
		if len(segs) == 2 {
			return segs[1], true
		}
		return "", false
	}
	if len(segs) == 1 {
		return segs[0], true
	}
	return "", false
}
