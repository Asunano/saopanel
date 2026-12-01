package site

// The status codes the transport answers with.
//
// A code is not a detail: a client decides whether to retry, whether to
// wait, or whether to give up, and it decides that from the code. So the
// code has to say the same thing every time.

import "testing"

// TestStatusForTheBusySiteIsAConflict: a site that is being changed right
// now is not a request nginx would not take. It is a request that collides
// with the state of the site, which is what a conflict is.
func TestStatusForTheBusySiteIsAConflict(t *testing.T) {
	if got := statusFor(CodeSiteBusy); got != 409 {
		t.Fatalf("statusFor(%s) = %d, want 409", CodeSiteBusy, got)
	}
}

// TestStatusForTheOtherCodesDidNotMove: the fix for the busy site must not
// have changed the meaning of any other code.
func TestStatusForTheOtherCodesDidNotMove(t *testing.T) {
	for code, want := range map[string]int{
		"domain_taken":               409,
		"include_conflict":           409,
		"reconcile_needed":           409,
		"site_exists":                409,
		"version_is_current":         409,
		"node_offline":               503,
		"nginx_missing":              503,
		"store_unavailable":          503,
		"version_not_found":          404,
		"trash_not_found":            404,
		"site_not_found":             404,
		"trash_expired":              410,
		"write_failed":               500,
		"root_failed":                500,
		"log_dir_failed":             500,
		"snapshot_failed":            500,
		"read_failed":                500,
		"delete_failed":              500,
		"include_failed":             500,
		"internal":                   500,
		"nginx_test_failed":          422,
		"nginx_reload_failed":        422,
		"rollback_invalid":           422,
		"args_invalid":               422,
		"confirm_required":           422,
		"the_site_does_not_exist":    422,
		"a_site_with_that_id_exists": 422,
	} {
		if got := statusFor(code); got != want {
			t.Fatalf("statusFor(%s) = %d, want %d", code, got, want)
		}
	}
}

// TestStatusForSiteDatabaseCodes pins the site/database HTTP contract. These
// codes are used by the site detail page: an admin gate is 403, a missing
// catalog object is 404, a missing binding table is 503, and a malformed bind
// request is 422.
func TestStatusForSiteDatabaseCodes(t *testing.T) {
	for code, want := range map[string]int{
		CodeAdminRequired:           403,
		CodeDatabaseServerNotFound:  404,
		CodeDatabaseNotFound:        404,
		CodeDatabaseBindingNotFound: 404,
		CodeDatabaseBindingStore:    503,
		CodeDatabaseBindingInvalid:  422,
	} {
		if got := statusFor(code); got != want {
			t.Fatalf("statusFor(%s) = %d, want %d", code, got, want)
		}
	}
}
