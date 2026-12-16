package agentcore

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// apiRedisManager is the fixture backend: it records what the HTTP layer passed
// on and returns the configured value or one error for every call.
type apiRedisManager struct {
	status       protocol.RedisStatus
	scan         protocol.RedisScanResult
	value        protocol.RedisValue
	writeResult  protocol.RedisKeyWriteResult
	deleteResult protocol.RedisDeleteResult
	expireResult protocol.RedisExpireResult
	flushResult  protocol.RedisFlushResult
	backup       protocol.RedisBackup
	backups      protocol.RedisBackupList
	backupResult protocol.RedisBackupDeleteResult
	err          error
	calls        int
	conn         string
	db           int
	scanDB       int
	scanMatch    string
	scanCursor   string
	valueDB      int
	valueKey     string
	writeReq     protocol.RedisKeyWriteRequest
	deleteReq    protocol.RedisDeleteKeysRequest
	expireReq    protocol.RedisExpireRequest
	flushConfirm string
	backupName   string
	backupConf   string
	openName     string
	openFile     *os.File
	openInfo     os.FileInfo
	openErr      error
	openFn       func() (*os.File, os.FileInfo, error)
	backupDL     time.Time

	connList   protocol.RedisConnectionList
	connResult protocol.RedisConnection
	connInput  protocol.RedisConnectionInput
	connID     string
	connErr    error
}

func (f *apiRedisManager) record(db int, conn string) {
	f.calls++
	f.db = db
	f.conn = conn
}

func (f *apiRedisManager) Status(_ context.Context, db int, conn string) (protocol.RedisStatus, error) {
	f.record(db, conn)
	return f.status, f.err
}

func (f *apiRedisManager) Scan(_ context.Context, db int, conn, match, cursor string) (protocol.RedisScanResult, error) {
	f.record(db, conn)
	f.scanDB = db
	f.scanMatch, f.scanCursor = match, cursor
	return f.scan, f.err
}

func (f *apiRedisManager) Value(_ context.Context, db int, conn, key string) (protocol.RedisValue, error) {
	f.record(db, conn)
	f.valueDB = db
	f.valueKey = key
	return f.value, f.err
}

func (f *apiRedisManager) Create(_ context.Context, db int, conn string,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	f.record(db, conn)
	f.writeReq = req
	result := f.writeResult
	if result.Key == "" {
		result = protocol.RedisKeyWriteResult{Key: req.Key, Type: req.Type, TTLSeconds: req.TTLSeconds}
	}
	return result, f.err
}

func (f *apiRedisManager) Update(_ context.Context, db int, conn string,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	f.record(db, conn)
	f.writeReq = req
	result := f.writeResult
	if result.Key == "" {
		result = protocol.RedisKeyWriteResult{Key: req.Key, Type: req.Type, TTLSeconds: req.TTLSeconds}
	}
	return result, f.err
}

func (f *apiRedisManager) DeleteKeys(_ context.Context, db int, conn string,
	req protocol.RedisDeleteKeysRequest) (protocol.RedisDeleteResult, error) {
	f.record(db, conn)
	f.deleteReq = req
	return f.deleteResult, f.err
}

func (f *apiRedisManager) Expire(_ context.Context, db int, conn string,
	req protocol.RedisExpireRequest) (protocol.RedisExpireResult, error) {
	f.record(db, conn)
	f.expireReq = req
	return f.expireResult, f.err
}

func (f *apiRedisManager) Flush(_ context.Context, db int, conn, confirm string) (protocol.RedisFlushResult, error) {
	f.record(db, conn)
	f.flushConfirm = confirm
	if f.flushResult == (protocol.RedisFlushResult{}) {
		f.flushResult = protocol.RedisFlushResult{Flushed: true, DB: db}
	}
	return f.flushResult, f.err
}

func (f *apiRedisManager) Backup(ctx context.Context, conn string) (protocol.RedisBackup, error) {
	f.record(0, conn)
	if deadline, ok := ctx.Deadline(); ok {
		f.backupDL = deadline
	}
	return f.backup, f.err
}

func (f *apiRedisManager) ListBackups(_ context.Context, conn string) (protocol.RedisBackupList, error) {
	f.record(0, conn)
	return f.backups, f.err
}

func (f *apiRedisManager) DeleteBackup(_ context.Context, conn, name, confirm string) (
	protocol.RedisBackupDeleteResult, error) {
	f.record(0, conn)
	f.backupName, f.backupConf = name, confirm
	return f.backupResult, f.err
}

func (f *apiRedisManager) OpenBackup(_ context.Context, conn, name string) (*os.File, os.FileInfo, error) {
	f.record(0, conn)
	f.openName = name
	if f.openFn != nil {
		return f.openFn()
	}
	if f.openErr != nil {
		return nil, nil, f.openErr
	}
	return f.openFile, f.openInfo, f.err
}

func newRedisTestServer(t *testing.T, mgr redisManager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.redis = mgr
	return s
}

func redisKeyURL(key string, query url.Values) string {
	target := apiPathRedisKeys + "/" + url.PathEscape(key)
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return target
}

func TestAPIRedisStatus(t *testing.T) {
	mgr := &apiRedisManager{status: protocol.RedisStatus{
		Version: "7.2.4", Port: 6379, Socket: "/run/saopanel/redis/redis.sock",
		DBSize: 3, UsedMemory: 1024, AOFEnabled: true,
		DBs: []protocol.RedisDB{{Index: 0, Keys: 2, Expires: 1}, {Index: 1, Keys: 1}},
	}}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, apiPathRedisStatus, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.RedisStatus](t, envelopeOf(t, rec))
	if out.Version != "7.2.4" || out.DBSize != 3 || out.UsedMemory != 1024 || !out.AOFEnabled {
		t.Fatalf("status payload = %+v", out)
	}
	// P9-2: the overview carries the program's port/socket and the per-db
	// keyspace, because the page no longer has a config or backup surface.
	if out.Port != 6379 || out.Socket != "/run/saopanel/redis/redis.sock" {
		t.Fatalf("connection payload = %+v", out)
	}
	if len(out.DBs) != 2 || out.DBs[0].Index != 0 || out.DBs[0].Keys != 2 ||
		out.DBs[0].Expires != 1 || out.DBs[1].Index != 1 {
		t.Fatalf("keyspace payload = %+v", out.DBs)
	}

	wantAPIError(t, apiDo(t, s, http.MethodPost, apiPathRedisStatus, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiDo(t, s, http.MethodGet, apiPathRedisStatus, "", ""),
		http.StatusUnauthorized, "unauthenticated")
}

func TestAPIRedisKeys(t *testing.T) {
	mgr := &apiRedisManager{scan: protocol.RedisScanResult{
		Cursor: "42", Keys: []string{"user:1", "user:2"}, Count: 2, Skipped: 1,
	}}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, apiPathRedisKeys, url.Values{"match": {"user:*"}, "cursor": {"17"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.scanMatch != "user:*" || mgr.scanCursor != "17" {
		t.Fatalf("scan args = %q %q", mgr.scanMatch, mgr.scanCursor)
	}
	out := dataAs[protocol.RedisScanResult](t, envelopeOf(t, rec))
	if out.Cursor != "42" || out.Count != 2 || out.Skipped != 1 || len(out.Keys) != 2 {
		t.Fatalf("scan payload = %+v", out)
	}

	// An invalid cursor and an oversized glob fail validation, not redis-cli.
	wantAPIError(t, apiGet(t, s, apiPathRedisKeys, url.Values{"cursor": {"abc"}}),
		http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
	longMatch := ""
	for i := 0; i < redisctl.MaxPatternBytes+1; i++ {
		longMatch += "a"
	}
	wantAPIError(t, apiGet(t, s, apiPathRedisKeys, url.Values{"match": {longMatch}}),
		http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
	wantAPIError(t, apiDo(t, s, http.MethodDelete, apiPathRedisKeys, apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")
	wantAPIError(t, apiGet(t, s, apiPathRedisKeys+"/", nil),
		http.StatusNotFound, "not_found")
}

func TestAPIRedisKeysSelectsDB(t *testing.T) {
	mgr := &apiRedisManager{scan: protocol.RedisScanResult{
		Cursor: "8", Keys: []string{"user:1"}, Count: 1,
	}}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, apiPathRedisKeys, url.Values{
		"db": {"2"}, "match": {"user:*"}, "cursor": {"7"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.scanDB != 2 || mgr.scanMatch != "user:*" || mgr.scanCursor != "7" {
		t.Fatalf("scan args = db %d match %q cursor %q", mgr.scanDB, mgr.scanMatch, mgr.scanCursor)
	}

	// No db query defaults to db 0.
	rec = apiGet(t, s, apiPathRedisKeys, nil)
	if rec.Code != http.StatusOK || mgr.scanDB != 0 {
		t.Fatalf("default scan: status=%d db=%d", rec.Code, mgr.scanDB)
	}

	// Boundary 255 is accepted.
	rec = apiGet(t, s, apiPathRedisKeys, url.Values{"db": {"255"}})
	if rec.Code != http.StatusOK || mgr.scanDB != 255 {
		t.Fatalf("db255 scan: status=%d db=%d", rec.Code, mgr.scanDB)
	}

	for _, raw := range []string{"abc", "-1", "256", "1.5", "+1"} {
		wantAPIError(t, apiGet(t, s, apiPathRedisKeys, url.Values{"db": {raw}}),
			http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
	}
}

func TestAPIRedisValue(t *testing.T) {
	mgr := &apiRedisManager{value: protocol.RedisValue{
		Key: "user name", Type: "string", TTL: 60, Value: "alice", Length: 5,
	}}
	s := newRedisTestServer(t, mgr)
	rec := apiGet(t, s, redisKeyURL("user name", nil), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if mgr.valueKey != "user name" {
		t.Fatalf("value key = %q", mgr.valueKey)
	}
	out := dataAs[protocol.RedisValue](t, envelopeOf(t, rec))
	if out.Key != "user name" || out.Value != "alice" || out.Type != "string" || out.TTL != 60 {
		t.Fatalf("value payload = %+v", out)
	}

	// A key containing "/" travels as one escaped segment.
	rec = apiGet(t, s, apiPathRedisKeys+"/"+url.PathEscape("app/cache/1"), nil)
	if rec.Code != http.StatusOK || mgr.valueKey != "app/cache/1" {
		t.Fatalf("slash key: status = %d, key = %q", rec.Code, mgr.valueKey)
	}
	wantAPIError(t, apiGet(t, s, apiPathRedisKeys+"/app/cache/1", nil),
		http.StatusNotFound, "not_found")
	wantAPIError(t, apiDo(t, s, http.MethodPatch, redisKeyURL("k", nil), apiTestToken, ""),
		http.StatusMethodNotAllowed, "method_not_allowed")

	// db selects the database for the key read; absent defaults to 0.
	if mgr.valueDB != 0 {
		t.Fatalf("default value db = %d, want 0", mgr.valueDB)
	}
	rec = apiGet(t, s, redisKeyURL("foo bar", url.Values{"db": {"3"}}), nil)
	if rec.Code != http.StatusOK || mgr.valueDB != 3 || mgr.valueKey != "foo bar" {
		t.Fatalf("value db3: status=%d db=%d key=%q", rec.Code, mgr.valueDB, mgr.valueKey)
	}
	for _, raw := range []string{"abc", "-1", "256"} {
		wantAPIError(t, apiGet(t, s, redisKeyURL("foo bar", url.Values{"db": {raw}}), nil),
			http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid)
	}
}

func TestAPIRedisUnavailable(t *testing.T) {
	s := newRedisTestServer(t, nil)
	wantAPIError(t, apiGet(t, s, apiPathRedisStatus, nil),
		http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
	wantAPIError(t, apiGet(t, s, apiPathRedisKeys, nil),
		http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
	wantAPIError(t, apiGet(t, s, redisKeyURL("k", nil), nil),
		http.StatusServiceUnavailable, protocol.CodeRedisUnavailable)
}

func TestAPIRedisErrorMapping(t *testing.T) {
	cases := []struct {
		code   string
		status int
	}{
		{protocol.CodeRedisKeyInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeRedisUnsupported, http.StatusUnprocessableEntity},
		{protocol.CodeRedisRequestInvalid, http.StatusUnprocessableEntity},
		{protocol.CodeRedisKeyNotFound, http.StatusNotFound},
		{protocol.CodeRedisUnavailable, http.StatusServiceUnavailable},
		{protocol.CodeRedisCLIMissing, http.StatusServiceUnavailable},
		{protocol.CodeRedisAuthFailed, http.StatusServiceUnavailable},
		{protocol.CodeRedisTimeout, http.StatusGatewayTimeout},
		{protocol.CodeRedisError, http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := redisHTTPStatus(tc.code); got != tc.status {
			t.Fatalf("redisHTTPStatus(%q) = %d, want %d", tc.code, got, tc.status)
		}
	}
	if got := redisHTTPStatus("something_else"); got != http.StatusBadGateway {
		t.Fatalf("unknown code status = %d, want 502", got)
	}

	mgr := &apiRedisManager{err: redisctl.Coded(protocol.CodeRedisTimeout, "Redis 操作超时")}
	s := newRedisTestServer(t, mgr)
	wantAPIError(t, apiGet(t, s, apiPathRedisStatus, nil),
		http.StatusGatewayTimeout, protocol.CodeRedisTimeout)

	mgr.err = errors.New("boom")
	wantAPIError(t, apiGet(t, s, apiPathRedisStatus, nil),
		http.StatusBadGateway, protocol.CodeRedisError)
}

func TestAPIRedisCapabilityDomain(t *testing.T) {
	if agentapi.DomainRedis != "redis" {
		t.Fatalf("DomainRedis = %q", agentapi.DomainRedis)
	}
	dom := redisDomainCapability()
	want := []string{"status", "keys", "value", "write", "delete", "expire", "flush", "backups"}
	if !dom.Read || !dom.Write || dom.LongTasks || dom.Approval != agentapi.ApprovalRequiredForWrite {
		t.Fatalf("redis domain = %+v", dom)
	}
	if len(dom.Features) != len(want) {
		t.Fatalf("features = %v, want %v", dom.Features, want)
	}
	for i := range want {
		if dom.Features[i] != want[i] {
			t.Fatalf("features = %v, want %v", dom.Features, want)
		}
	}
	if dom.Streaming == nil {
		t.Fatal("streaming must be [], not null")
	}
}
