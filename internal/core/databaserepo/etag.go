package databaserepo

// ETag derivation. The API's validator is "<kind>:<id>:<version>" where the
// version is the row's resource_version (agent-api §7.1, §7.6). The double
// quotes are part of the value, not of this function's formatting: the contract
// requires a quoted strong validator and the HTTP layer writes the string
// verbatim into ETag/If-Match.
//
// The two kinds keep distinct prefixes. `db:` is the contract's DatabaseServer
// validator (agent-api §7.7: `"db:<server_id>:<resource_version>"`) and is the
// If-Match value for every child write — creating or deleting a database, a
// user or a backup. A database row's own validator is `dbserver:`; it is a
// display/conditional-GET value and never a write precondition (agent-api
// §7.7), so it is not compared against a parent If-Match. One prefix never
// addresses two resources: a client holding an If-Match string does not have to
// guess which kind the server meant.

import "strconv"

// ServerETag returns `"db:<id>:<resource_version>"`, the strong validator of one
// DatabaseServer row and the parent If-Match value of its child writes. The same
// row version always yields the same string, and every successful UpdateServer
// changes it.
func ServerETag(id string, resourceVersion int) string {
	return `"db:` + id + `:` + strconv.Itoa(resourceVersion) + `"`
}

// ETag is ServerETag for the row's current counter.
func (s Server) ETag() string { return ServerETag(s.ID, s.ResourceVersion) }

// DatabaseETag returns `"dbserver:<id>:<resource_version>"`, the validator of
// one schema row. It is a display/conditional-GET value, not a precondition:
// schema writes carry the parent server's If-Match.
func DatabaseETag(id string, resourceVersion int) string {
	return `"dbserver:` + id + `:` + strconv.Itoa(resourceVersion) + `"`
}

// ETag is DatabaseETag for the row's current counter.
func (d Database) ETag() string { return DatabaseETag(d.ID, d.ResourceVersion) }
