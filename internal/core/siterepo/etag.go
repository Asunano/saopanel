package siterepo

// ETag derivation. The API's validator is "<kind>:<id>:<version>" where the
// version is the row's resource_version (agent-api §7.1). The double quotes
// are part of the value, not of this function's formatting: §7.1 requires a
// quoted strong validator, and the HTTP layer writes the string verbatim into
// ETag/If-Match. The id is not escaped because a site id is [a-z0-9-] by
// construction; an id with a quote in it would already fail validation.

import "strconv"

// SiteETag returns `"site:<id>:<resource_version>"`, the strong validator of
// one site row. The same row version always yields the same string, and any
// write that bumps resource_version changes it.
func SiteETag(id string, resourceVersion int) string {
	return `"site:` + id + `:` + strconv.Itoa(resourceVersion) + `"`
}

// ETag is SiteETag for the row's current counters.
func (s Site) ETag() string { return SiteETag(s.ID, s.ResourceVersion) }
