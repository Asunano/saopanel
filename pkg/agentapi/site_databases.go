package agentapi

// P4d-6 site-database bindings: the DTOs of
// GET/POST /v1/sites/{id}/databases and
// DELETE /v1/sites/{id}/databases/{database_id}. They live in their own file so
// sites.go stays inside the architecture line budget; the site domain name and
// the rest of the site DTOs are still there.

import "time"

// SiteDatabase is one sp_site_databases row: a database bound to a site
// (P4d-6). The relationship is a link, not ownership: removing it leaves both
// the site and the database alone.
//
// ServerID repeats the database's server at bind time. A reader can render the
// binding without resolving the database row, but sp_databases remains the
// authority on which server a schema belongs to. There is no resource_version:
// a binding is a child operation of the site, and the site's If-Match is the
// concurrency guard (agent-data-ownership §2.8).
type SiteDatabase struct {
	SiteID     string    `json:"site_id"`
	DatabaseID string    `json:"database_id"`
	ServerID   string    `json:"server_id"`
	Purpose    string    `json:"purpose"`
	CreatedAt  time.Time `json:"created_at"`
}

// SiteDatabaseList is the payload of GET /v1/sites/{id}/databases. Items is
// always an array (never null), ordered by database_id so two reads of the same
// site agree. The binding set is small, so there is no cursor and no has_more.
type SiteDatabaseList struct {
	Items []SiteDatabase `json:"items"`
}

// SiteDatabaseBind is the body of POST /v1/sites/{id}/databases. DatabaseID and
// ServerID are required: the server is copied onto the binding, and the agent
// must not have to resolve a database row it was not told about. Purpose is the
// per-site note (what this site uses the schema for) and may be empty.
//
// The bindings carry no writable fields of their own: a re-bind is a conflict,
// and an edit is an unbind plus a bind, so there is no update body.
type SiteDatabaseBind struct {
	DatabaseID string `json:"database_id"`
	ServerID   string `json:"server_id"`
	Purpose    string `json:"purpose,omitempty"`
}
