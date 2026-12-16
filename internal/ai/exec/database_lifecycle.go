package exec

// Database registry skills (P0 WS-C): servers, schemas, accounts, grants,
// passwords and backups on the agent's /v1/database surface. The four legacy
// tools stay in database.go; password arguments never enter a result or error.
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	pathpkg "path"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/tool"
	"strings"
	"time"
)

const (
	dbServersPath      = "/v1/database/servers"
	dbDatabasesPath    = "/v1/database/databases"
	dbBackupsPath      = "/v1/database/backups"
	dbIDMaxLen         = 64
	dbWriteTimeout     = 2 * time.Minute
	dbEmptySchema      = `{"type":"object","properties":{}}`
	dbServerIDSchema   = `{"type":"object","required":["server_id"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"}}}`
	dbCreateSchema     = `{"type":"object","required":["server_id","name"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"id":{"type":"string","description":"新数据库 id，省略时由节点按 <server_id>:<name> 生成"},"name":{"type":"string","description":"数据库名"},"charset":{"type":"string","description":"字符集，如 utf8mb4"},"purpose":{"type":"string","description":"用途备注"}}}`
	dbDatabaseIDSchema = `{"type":"object","required":["database_id"],"properties":{"database_id":{"type":"string","description":"数据库 id，取自 database.databases"}}}`
	dbBackupIDSchema   = `{"type":"object","required":["backup_id"],"properties":{"backup_id":{"type":"string","description":"数据库备份 id"}}}`
	dbUsersSchema      = `{"type":"object","required":["server_id"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"database":{"type":"string","description":"可选：数据库名"}}}`
	dbUserCreateSchema = `{"type":"object","required":["server_id","user","password"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"user":{"type":"string","description":"新账号名"},"host":{"type":"string","description":"MariaDB 账号 host，默认 %；PostgreSQL 须省略"},"password":{"type":"string","description":"密码（8-256 字节）；不会回显"},"database":{"type":"string","description":"可选：授予该库的 DML 权限"}}}`
	dbUserDropSchema   = `{"type":"object","required":["server_id","user"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"user":{"type":"string","description":"要删除的账号名"},"host":{"type":"string","description":"MariaDB 账号 host，默认 %"}}}`
	dbGrantsSchema     = `{"type":"object","required":["server_id","user"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"user":{"type":"string","description":"账号名"},"database":{"type":"string","description":"可选：数据库名"},"host":{"type":"string","description":"MariaDB 账号 host，默认 %"}}}`
	dbGrantSchema      = `{"type":"object","required":["server_id","user","database","privileges"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"user":{"type":"string","description":"账号名"},"host":{"type":"string","description":"MariaDB 账号 host，默认 %"},"database":{"type":"string","description":"目标数据库名"},"table":{"type":"string","description":"可选：限定到单表，省略为整库"},"privileges":{"type":"array","items":{"type":"string","enum":["SELECT","INSERT","UPDATE","DELETE"]},"description":"授予或撤销的 DML 权限集合"}}}`
	dbPasswordSchema   = `{"type":"object","required":["server_id","user","password"],"properties":{"server_id":{"type":"string","description":"数据库服务器 id"},"user":{"type":"string","description":"账号名"},"host":{"type":"string","description":"MariaDB 账号 host，默认 %"},"password":{"type":"string","description":"新密码（8-256 字节）；不会回显"}}}`
)

type (
	dbServerIDArgs struct {
		ServerID string `json:"server_id"`
	}
	dbDatabaseIDArgs struct {
		DatabaseID string `json:"database_id"`
	}
	dbBackupIDArgs struct {
		BackupID string `json:"backup_id"`
	}
	dbCreateArgs struct {
		ServerID string `json:"server_id"`
		ID       string `json:"id,omitempty"`
		Name     string `json:"name"`
		Charset  string `json:"charset,omitempty"`
		Purpose  string `json:"purpose,omitempty"`
	}
	dbUsersArgs struct {
		ServerID string `json:"server_id"`
		Database string `json:"database,omitempty"`
	}
	dbUserDropArgs struct {
		ServerID string `json:"server_id"`
		User     string `json:"user"`
		Host     string `json:"host,omitempty"`
	}
	dbGrantsArgs struct {
		dbUserDropArgs
		Database string `json:"database,omitempty"`
	}
	dbUserCreateArgs struct {
		dbUserDropArgs
		Password string `json:"password"`
		Database string `json:"database,omitempty"`
	}
	dbGrantArgs struct {
		dbUserDropArgs
		Database   string   `json:"database"`
		Table      string   `json:"table,omitempty"`
		Privileges []string `json:"privileges"`
	}
	dbPasswordArgs struct {
		dbUserDropArgs
		Password string `json:"password"`
	}
	dbCallSpec struct {
		method string
		path   string
		body   any
		header http.Header
	}
)

func (r *Runner) databaseLifecycleTools() []tool.Tool {
	return append(r.dbLifecycleReadTools(), r.dbLifecycleWriteTools()...)
}
func decodeDBArgs[T any](raw json.RawMessage) (T, error) {
	var a T
	if err := decodeArgs(raw, &a); err != nil {
		var zero T
		return zero, argsErr(err)
	}
	return a, nil
}
func (r *Runner) dbReadTool(name, title, desc, schema string, build func(json.RawMessage) (string, error)) tool.Tool {
	return tool.Tool{Name: name, Title: title, Risk: tool.RiskRead, Idempotent: true, Desc: desc, Schema: json.RawMessage(schema), Call: r.run("database", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
		path, err := build(raw)
		if err != nil {
			return nil, err
		}
		out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
		if err != nil {
			return nil, err
		}
		return dataObject(out), nil
	})}
}
func (r *Runner) dbWriteTool(name, title, desc, schema string, risk tool.Risk, approvalTool, approvalRisk string, build func(context.Context, json.RawMessage) (dbCallSpec, error)) tool.Tool {
	return tool.Tool{Name: name, Title: title, Desc: desc, Risk: risk, Schema: json.RawMessage(schema), Call: r.run("database", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
		sp, err := build(ctx, raw)
		if err != nil {
			return nil, err
		}
		var out json.RawMessage
		if sp.header != nil {
			out, err = r.callWithHeader(ctx, sp.method, sp.path, sp.body, approval(approvalTool, approvalRisk), dbWriteTimeout, sp.header)
		} else {
			out, err = r.call(ctx, sp.method, sp.path, sp.body, approval(approvalTool, approvalRisk), dbWriteTimeout)
		}
		if err != nil {
			return nil, err
		}
		return dataObject(out), nil
	})}
}
func requiredDBText(field, raw string, maxLen int) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > maxLen || hasControl(v) {
		return "", fmt.Errorf("args_invalid: %s is required and must not contain control characters", field)
	}
	return v, nil
}
func dbPrivilegesArg(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("args_invalid: privileges is required")
	}
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "SELECT" && p != "INSERT" && p != "UPDATE" && p != "DELETE" {
			return nil, fmt.Errorf("args_invalid: privileges must be a subset of SELECT, INSERT, UPDATE, DELETE")
		}
		out = append(out, p)
	}
	return out, nil
}
func dbPasswordArg(raw string) (string, error) {
	if len(raw) < 8 || len(raw) > 256 || strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
		return "", fmt.Errorf("args_invalid: password must be 8..256 bytes without NUL or newlines")
	}
	return raw, nil
}
func dbIDPath[T any](raw json.RawMessage, field string, get func(T) string, base, suffix string) (string, error) {
	a, err := decodeDBArgs[T](raw)
	if err != nil {
		return "", err
	}
	id, err := pathIDArg(field, get(a), dbIDMaxLen)
	if err != nil {
		return "", err
	}
	return base + "/" + id + suffix, nil
}
func dbUserPath(serverRaw, userRaw, suffix string) (string, string, error) {
	serverID, err := pathIDArg("server_id", serverRaw, dbIDMaxLen)
	if err != nil {
		return "", "", err
	}
	user, err := pathIDArg("user", userRaw, dbIDMaxLen)
	if err != nil {
		return "", "", err
	}
	return user, dbServersPath + "/" + serverID + "/users/" + user + suffix, nil
}
func dbQuery(database, host string) url.Values {
	q := url.Values{}
	if database = strings.TrimSpace(database); database != "" {
		q.Set("database", database)
	}
	if host = strings.TrimSpace(host); host != "" {
		q.Set("host", host)
	}
	return q
}
func dbUsersReadPath(raw json.RawMessage) (string, error) {
	a, err := decodeDBArgs[dbUsersArgs](raw)
	if err != nil {
		return "", err
	}
	serverID, err := pathIDArg("server_id", a.ServerID, dbIDMaxLen)
	if err != nil {
		return "", err
	}
	return withQuery(dbServersPath+"/"+serverID+"/users", dbQuery(a.Database, "")), nil
}
func dbGrantsReadPath(raw json.RawMessage) (string, error) {
	a, err := decodeDBArgs[dbGrantsArgs](raw)
	if err != nil {
		return "", err
	}
	_, path, err := dbUserPath(a.ServerID, a.User, "/grants")
	if err != nil {
		return "", err
	}
	return withQuery(path, dbQuery(a.Database, a.Host)), nil
}
func (r *Runner) dbLifecycleReadTools() []tool.Tool {
	return []tool.Tool{
		r.dbReadTool("database.servers", "数据库服务器列表", "列出节点已注册的数据库服务器（GET /v1/database/servers）。", dbEmptySchema, func(raw json.RawMessage) (string, error) {
			_, err := decodeDBArgs[struct{}](raw)
			return dbServersPath, err
		}),
		r.dbReadTool("database.server.get", "读取数据库服务器", "读取一个已注册数据库服务器的详情（GET /v1/database/servers/{id}）。", dbServerIDSchema, func(raw json.RawMessage) (string, error) {
			return dbIDPath[dbServerIDArgs](raw, "server_id", func(a dbServerIDArgs) string { return a.ServerID }, dbServersPath, "")
		}),
		r.dbReadTool("database.databases", "服务器数据库列表", "列出某个数据库服务器下的库（GET /v1/database/servers/{id}/databases）。", dbServerIDSchema, func(raw json.RawMessage) (string, error) {
			return dbIDPath[dbServerIDArgs](raw, "server_id", func(a dbServerIDArgs) string { return a.ServerID }, dbServersPath, "/databases")
		}),
		r.dbReadTool("database.backups", "数据库备份列表", "列出某个数据库的备份记录（GET /v1/database/databases/{id}/backups）。", dbDatabaseIDSchema, func(raw json.RawMessage) (string, error) {
			return dbIDPath[dbDatabaseIDArgs](raw, "database_id", func(a dbDatabaseIDArgs) string { return a.DatabaseID }, dbDatabasesPath, "/backups")
		}),
		r.dbReadTool("database.backup.get", "读取数据库备份", "读取一个数据库备份记录（GET /v1/database/backups/{id}）。", dbBackupIDSchema, func(raw json.RawMessage) (string, error) {
			return dbIDPath[dbBackupIDArgs](raw, "backup_id", func(a dbBackupIDArgs) string { return a.BackupID }, dbBackupsPath, "")
		}),
		r.dbReadTool("database.users", "数据库账号列表", "列出数据库服务器上的账号（GET /v1/database/servers/{id}/users）。", dbUsersSchema, dbUsersReadPath),
		r.dbReadTool("database.grants", "数据库账号授权列表", "列出数据库账号的授权（GET /v1/database/servers/{id}/users/{user}/grants）。", dbGrantsSchema, dbGrantsReadPath),
	}
}
func dbCreateBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	a, err := decodeDBArgs[dbCreateArgs](raw)
	if err != nil {
		return dbCallSpec{}, err
	}
	serverID, err := pathIDArg("server_id", a.ServerID, dbIDMaxLen)
	if err != nil {
		return dbCallSpec{}, err
	}
	name, err := requiredDBText("name", a.Name, 128)
	if err != nil {
		return dbCallSpec{}, err
	}
	id := strings.TrimSpace(a.ID)
	if id != "" {
		if id, err = pathIDArg("id", id, dbIDMaxLen); err != nil {
			return dbCallSpec{}, err
		}
	}
	body := map[string]string{"id": id, "server_id": serverID, "name": name, "charset": strings.TrimSpace(a.Charset), "purpose": strings.TrimSpace(a.Purpose)}
	return dbCallSpec{method: "POST", path: dbServersPath + "/" + serverID + "/databases", body: body}, nil
}
func (r *Runner) dbDropBuild(ctx context.Context, raw json.RawMessage) (dbCallSpec, error) {
	path, err := dbIDPath[dbDatabaseIDArgs](raw, "database_id", func(a dbDatabaseIDArgs) string { return a.DatabaseID }, dbDatabasesPath, "")
	if err != nil {
		return dbCallSpec{}, err
	}
	databaseID := pathpkg.Base(path)
	out, err := r.call(ctx, "GET", dbDatabasesPath+"/"+databaseID, nil, nil, timeMinute)
	if err != nil {
		return dbCallSpec{}, err
	}
	var row struct {
		ServerID string `json:"server_id"`
	}
	if err := json.Unmarshal(out, &row); err != nil || strings.TrimSpace(row.ServerID) == "" {
		return dbCallSpec{}, fmt.Errorf("agent_bad_response: 数据库记录缺少 server_id")
	}
	serverID, err := pathIDArg("server_id", row.ServerID, dbIDMaxLen)
	if err != nil {
		return dbCallSpec{}, err
	}
	srvOut, err := r.call(ctx, "GET", dbServersPath+"/"+serverID, nil, nil, timeMinute)
	if err != nil {
		return dbCallSpec{}, err
	}
	var srv struct {
		ResourceVersion int `json:"resource_version"`
	}
	if err := json.Unmarshal(srvOut, &srv); err != nil || srv.ResourceVersion < 1 {
		return dbCallSpec{}, fmt.Errorf("agent_bad_response: 数据库服务器记录缺少 resource_version")
	}
	q := url.Values{"confirm": {databaseID}}
	return dbCallSpec{method: "DELETE", path: path + "?" + q.Encode(), header: http.Header{"If-Match": {fmt.Sprintf(`"db:%s:%d"`, serverID, srv.ResourceVersion)}}}, nil
}
func dbUserCreateBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	a, err := decodeDBArgs[dbUserCreateArgs](raw)
	if err != nil {
		return dbCallSpec{}, err
	}
	serverID, err := pathIDArg("server_id", a.ServerID, dbIDMaxLen)
	if err != nil {
		return dbCallSpec{}, err
	}
	user, err := requiredDBText("user", a.User, dbIDMaxLen)
	if err != nil {
		return dbCallSpec{}, err
	}
	password, err := dbPasswordArg(a.Password)
	if err != nil {
		return dbCallSpec{}, err
	}
	body := agentapi.DatabaseUserCreate{User: user, Host: strings.TrimSpace(a.Host), Password: password, Database: strings.TrimSpace(a.Database)}
	return dbCallSpec{method: "POST", path: dbServersPath + "/" + serverID + "/users", body: body}, nil
}
func dbUserDropBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	a, err := decodeDBArgs[dbUserDropArgs](raw)
	if err != nil {
		return dbCallSpec{}, err
	}
	user, path, err := dbUserPath(a.ServerID, a.User, "")
	if err != nil {
		return dbCallSpec{}, err
	}
	q := url.Values{"confirm": {user}}
	if host := strings.TrimSpace(a.Host); host != "" {
		q.Set("host", host)
	}
	return dbCallSpec{method: "DELETE", path: path + "?" + q.Encode()}, nil
}
func (r *Runner) dbGrantChangeSpec(raw json.RawMessage, revoke bool) (dbCallSpec, error) {
	a, err := decodeDBArgs[dbGrantArgs](raw)
	if err != nil {
		return dbCallSpec{}, err
	}
	user, path, err := dbUserPath(a.ServerID, a.User, "/grants")
	if err != nil {
		return dbCallSpec{}, err
	}
	db, err := requiredDBText("database", a.Database, 128)
	if err != nil {
		return dbCallSpec{}, err
	}
	privileges, err := dbPrivilegesArg(a.Privileges)
	if err != nil {
		return dbCallSpec{}, err
	}
	body := agentapi.DatabaseGrantChange{User: user, Host: strings.TrimSpace(a.Host), Database: db, Table: strings.TrimSpace(a.Table), Privileges: privileges}
	method := "POST"
	if revoke {
		method = "DELETE"
		body.Confirm = user + "@" + db
	}
	return dbCallSpec{method: method, path: path, body: body}, nil
}
func dbPasswordBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	a, err := decodeDBArgs[dbPasswordArgs](raw)
	if err != nil {
		return dbCallSpec{}, err
	}
	user, path, err := dbUserPath(a.ServerID, a.User, "/password")
	if err != nil {
		return dbCallSpec{}, err
	}
	password, err := dbPasswordArg(a.Password)
	if err != nil {
		return dbCallSpec{}, err
	}
	body := agentapi.DatabasePasswordChange{Host: strings.TrimSpace(a.Host), Password: password, Confirm: user}
	return dbCallSpec{method: "PUT", path: path, body: body}, nil
}
func dbBackupRestoreBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	base, err := dbIDPath[dbBackupIDArgs](raw, "backup_id", func(a dbBackupIDArgs) string { return a.BackupID }, dbBackupsPath, "")
	if err != nil {
		return dbCallSpec{}, err
	}
	return dbCallSpec{method: "POST", path: base + "/restore", body: map[string]string{"confirm": pathpkg.Base(base)}}, nil
}
func dbBackupDeleteBuild(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
	path, err := dbIDPath[dbBackupIDArgs](raw, "backup_id", func(a dbBackupIDArgs) string { return a.BackupID }, dbBackupsPath, "")
	if err != nil {
		return dbCallSpec{}, err
	}
	q := url.Values{"confirm": {pathpkg.Base(path)}}
	return dbCallSpec{method: "DELETE", path: path + "?" + q.Encode()}, nil
}
func (r *Runner) dbLifecycleWriteTools() []tool.Tool {
	return []tool.Tool{
		r.dbWriteTool("database.create", "创建数据库", "在一个已注册服务器上创建一个库（POST /v1/database/servers/{id}/databases）。", dbCreateSchema, tool.RiskWrite, "database.write", "write", dbCreateBuild),
		r.dbWriteTool("database.drop", "删除数据库", "删除一个已注册数据库及其引擎 schema（DELETE /v1/database/databases/{id}?confirm={id}），不可恢复；先读取数据库与父服务器生成父 server If-Match。", dbDatabaseIDSchema, tool.RiskDestructive, "database.delete", "destructive", r.dbDropBuild),
		r.dbWriteTool("database.users.create", "创建数据库账号", "在已注册服务器上创建账号（POST /v1/database/servers/{id}/users）；密码只发送给节点且不会回显。", dbUserCreateSchema, tool.RiskWrite, "database.user", "write", dbUserCreateBuild),
		r.dbWriteTool("database.users.drop", "删除数据库账号", "删除数据库服务器上的一个账号（DELETE /v1/database/servers/{id}/users/{user}?confirm={user}），不可恢复。", dbUserDropSchema, tool.RiskDestructive, "database.user.delete", "destructive", dbUserDropBuild),
		r.dbWriteTool("database.grant", "授予数据库权限", "给账号授予指定库/表的 DML 权限（POST /v1/database/servers/{id}/users/{user}/grants）。", dbGrantSchema, tool.RiskWrite, "database.grant", "write", func(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
			return r.dbGrantChangeSpec(raw, false)
		}),
		r.dbWriteTool("database.grant.revoke", "撤销数据库权限", "撤销账号在指定库/表上的权限（DELETE /v1/database/servers/{id}/users/{user}/grants），confirm 自动为 user@database。", dbGrantSchema, tool.RiskDestructive, "database.grant.delete", "destructive", func(_ context.Context, raw json.RawMessage) (dbCallSpec, error) {
			return r.dbGrantChangeSpec(raw, true)
		}),
		r.dbWriteTool("database.password.set", "重置数据库账号密码", "修改数据库账号密码（PUT /v1/database/servers/{id}/users/{user}/password）；confirm 自动为账号名，密码不会回显。", dbPasswordSchema, tool.RiskDestructive, "database.password", "destructive", dbPasswordBuild),
		r.dbWriteTool("database.backup.restore", "恢复数据库备份", "用备份覆盖恢复数据库（POST /v1/database/backups/{id}/restore），不可回滚；confirm 自动为 backup_id。", dbBackupIDSchema, tool.RiskDestructive, "database.restore", "destructive", dbBackupRestoreBuild),
		r.dbWriteTool("database.backup.delete", "删除数据库备份", "停用并删除一个数据库备份记录（DELETE /v1/database/backups/{id}?confirm={id}），不可恢复。", dbBackupIDSchema, tool.RiskDestructive, "database.backup.delete", "destructive", dbBackupDeleteBuild),
	}
}
