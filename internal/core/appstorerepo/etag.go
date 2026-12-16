package appstorerepo

// ETag derivation. The API's validator is "<kind>:<id>:<version>" where the
// version is the row's resource_version (agent-api §7.1, §7.6). The double
// quotes are part of the value, not of this function's formatting: the contract
// requires a quoted strong validator and the HTTP layer writes the string
// verbatim into ETag/If-Match. An app id is [a-z0-9-] by construction; an id
// with a quote in it would fail the manifest check long before this.

import "strconv"

// AppETag returns `"app:<id>:<resource_version>"`, the strong validator of one
// installed-app row. The same resource_version always yields the same string,
// and every write that bumps it changes the validator.
func AppETag(id string, resourceVersion int) string {
	return `"app:` + id + `:` + strconv.Itoa(resourceVersion) + `"`
}

// ETag is AppETag for the row's current counter.
func (rec Record) ETag() string { return AppETag(rec.ID, rec.ResourceVersion) }
