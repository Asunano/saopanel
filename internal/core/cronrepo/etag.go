package cronrepo

// ETag derivation. The API's validator is "<kind>:<id>:<version>" where the
// version is the row's resource_version (agent-api §9.5: an inventory row shows
// `"cron:backup-nightly:3"`). The double quotes are part of the value, not of
// this function's formatting: the contract requires a quoted strong validator
// and the HTTP layer writes the string verbatim into ETag/If-Match. An id with
// a quote in it is rejected by Create/Update, so the validator cannot be
// ambiguous.

import "strconv"

// CronETag returns `"cron:<id>:<resource_version>"`, the strong validator of one
// scheduled task. The same resource_version always yields the same string, and
// every user edit that bumps it changes the validator.
func CronETag(id string, resourceVersion int) string {
	return `"cron:` + id + `:` + strconv.Itoa(resourceVersion) + `"`
}

// ETag is CronETag for the row's current counter.
func (t Task) ETag() string { return CronETag(t.ID, t.ResourceVersion) }
