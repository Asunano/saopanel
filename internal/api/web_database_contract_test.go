package api

// P9-2 §3.1 browser contract: the database page is program-first, adoption is
// only in the advanced section, the row editor entry is gone, and the password
// reveal/root reset controls exist. The Go tests prove the server half; this one
// proves the web client actually calls it.

import (
	"os"
	"strings"
	"testing"
)

func TestWebDatabaseProgramsContract(t *testing.T) {
	api := readWebSource(t, "api/database.ts")
	for _, want := range []string{
		"'/api/v1/database/programs'",
		"/api/v1/database/programs/${encodeURIComponent(id)}",
		"/api/v1/database/passwords/",
		"root-password",
		"export interface DatabaseProgram",
		"export async function revealDatabasePassword",
		"export async function resetServerRootPassword",
		"initializeDatabaseProgramAdminConnection",
		"admin-connection",
		"admin_connection",
		"table?: string",
	} {
		if !strings.Contains(api, want) {
			t.Errorf("web/src/api/database.ts is missing %q", want)
		}
	}

	assertDatabaseIndex(t, readWebSource(t, "views/database/index.vue"))

	card := readWebSource(t, "views/database/components/ProgramCards.vue")
	for _, want := range []string{
		"重启", "卸载", "初始化管理连接", "设置",
		"program.data_size_bytes", "program.backup_count", "program.ports",
	} {
		if !strings.Contains(card, want) {
			t.Errorf("ProgramCards.vue is missing %q", want)
		}
	}
	assertProgramSettingsDialog(t, readWebSource(t, "views/database/components/ProgramSettingsDialog.vue"))

	admin := readWebSource(t, "views/database/components/ProgramAdminConnectionDialog.vue")
	for _, want := range []string{
		"initializeDatabaseProgramAdminConnection", "验证并保存", "confirm",
	} {
		if !strings.Contains(admin, want) {
			t.Errorf("ProgramAdminConnectionDialog.vue is missing %q", want)
		}
	}

	panel := readWebSource(t, "views/database/components/ServerDatabasePanel.vue")
	if strings.Contains(panel, "ServerSchemaModal") || strings.Contains(panel, "查看 Schema") {
		t.Error("ServerDatabasePanel still has the table/schema editor entry")
	}
}

func assertDatabaseIndex(t *testing.T, index string) {
	t.Helper()
	for _, want := range []string{
		"ProgramCards", "DatabaseServers", `show-adopt="false"`,
		"listDatabasePrograms", "EngineMenu", "RedisWorkspace",
		"ExternalConnectionsModal", "连接外部数据库",
	} {
		if !strings.Contains(index, want) {
			t.Errorf("database index.vue is missing %q", want)
		}
	}
	if strings.Contains(index, "QueryPanel") || strings.Contains(index, "SQL 编辑器") {
		t.Error("database page still advertises a row-level/SQL editor")
	}
	for _, unwanted := range []string{"PageHeader", "高级：已有数据库服务器"} {
		if strings.Contains(index, unwanted) {
			t.Errorf("database index.vue still contains %q", unwanted)
		}
	}
}

func assertProgramSettingsDialog(t *testing.T, dialog string) {
	t.Helper()
	for _, want := range []string{"MySQL 设置", "打开 phpMyAdmin", "/phpmyadmin/", "PostgreSQL"} {
		if !strings.Contains(dialog, want) {
			t.Errorf("ProgramSettingsDialog.vue is missing %q", want)
		}
	}
}

func TestWebDatabasePasswordRevealContract(t *testing.T) {
	users := readWebSource(t, "views/database/components/ServerUsersPanel.vue")
	for _, want := range []string{"PasswordRevealButton", "ServerRootCredential"} {
		if !strings.Contains(users, want) {
			t.Errorf("ServerUsersPanel.vue is missing %q", want)
		}
	}
	reveal := readWebSource(t, "views/database/components/PasswordRevealButton.vue")
	for _, want := range []string{"revealDatabasePassword", "显示密码", "database_password_not_saved"} {
		if !strings.Contains(reveal, want) {
			t.Errorf("PasswordRevealButton.vue is missing %q", want)
		}
	}
	root := readWebSource(t, "views/database/components/ServerRootCredential.vue")
	for _, want := range []string{"只有面板设置过的密码可以显示", "ServerRootPasswordDialog"} {
		if !strings.Contains(root, want) {
			t.Errorf("ServerRootCredential.vue is missing %q", want)
		}
	}
}

// readWebSource reads one file under web/src and skips the test when the web
// source is not part of this checkout (a packaged agent build).
func readWebSource(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/" + path)
	if os.IsNotExist(err) {
		t.Skip("web source is not part of this checkout")
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}
