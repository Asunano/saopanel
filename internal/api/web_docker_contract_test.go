package api

import (
	"os"
	"strings"
	"testing"
)

// TestWebDockerHostSettingsContract pins the browser half of the P9-3 wire
// contract. The Go tests prove the BFF forwards the routes; this one proves the
// web client actually calls them, uses the same JSON names, and keeps the
// second factor term the agent's destructive gate checks. It skips when the web
// source is not part of the checkout (a packaged agent build).
func TestWebDockerHostSettingsContract(t *testing.T) {
	apiFile, err := os.ReadFile("../../web/src/api/docker.ts")
	if os.IsNotExist(err) {
		t.Skip("web source is not part of this checkout")
	}
	if err != nil {
		t.Fatalf("read web api: %v", err)
	}
	api := string(apiFile)
	for _, want := range []string{
		"'/api/v1/docker/host/mirror'",
		"'/api/v1/docker/host/uninstall'",
		"method: 'PUT'",
		"keep_data: keepData",
		"export interface DockerEngineInfo",
		"export interface DockerMirrorConfig",
		"export interface DockerUninstallResult",
		"system_df",
		"remove_volumes",
	} {
		if !strings.Contains(api, want) {
			t.Errorf("web/src/api/docker.ts is missing %q", want)
		}
	}
	card, err := os.ReadFile("../../web/src/views/docker/components/DockerUninstallCard.vue")
	if err != nil {
		t.Fatalf("read uninstall card: %v", err)
	}
	uninstall := string(card)
	for _, want := range []string{
		"const UNINSTALL_CONFIRM = 'UNINSTALL DOCKER'",
		":expected=\"UNINSTALL_CONFIRM\"",
		"keepData",
		"uninstallDocker",
	} {
		if !strings.Contains(uninstall, want) {
			t.Errorf("DockerUninstallCard.vue is missing %q", want)
		}
	}
	settings, err := os.ReadFile("../../web/src/views/docker/components/DockerSettingsTab.vue")
	if err != nil {
		t.Fatalf("read settings tab: %v", err)
	}
	if !strings.Contains(string(settings), "DockerMirrorSettings") ||
		!strings.Contains(string(settings), "DockerUninstallCard") {
		t.Error("settings tab must render the mirror form and the uninstall card")
	}
}

// TestWebDockerLogFollowContract pins the browser half of the follow stream:
// the fetch URL (not EventSource), the bounded display and the fallback, so a
// backend without the route still shows a snapshot instead of an error loop.
func TestWebDockerLogFollowContract(t *testing.T) {
	apiFile, err := os.ReadFile("../../web/src/api/docker.ts")
	if os.IsNotExist(err) {
		t.Skip("web source is not part of this checkout")
	}
	if err != nil {
		t.Fatalf("read web api: %v", err)
	}
	api := string(apiFile)
	for _, want := range []string{
		"export function containerLogsStreamUrl",
		"/logs/stream?${query.toString()}",
		"timestamps: timestamps ? '1' : '0'",
		"getContainerLogs(id: string, tail = 200, timestamps = false)",
	} {
		if !strings.Contains(api, want) {
			t.Errorf("web/src/api/docker.ts is missing %q", want)
		}
	}
	composable, err := os.ReadFile("../../web/src/views/docker/useContainerLogs.ts")
	if err != nil {
		t.Fatalf("read log composable: %v", err)
	}
	src := string(composable)
	for _, want := range []string{
		"const MAX_LINES = 2000",
		"const MAX_CHARS = 512 * 1024",
		"new LogStreamUnsupportedError",
		"line.stream === 'stderr'",
		"getContainerLogs(id, tail, timestamps)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("useContainerLogs.ts is missing %q", want)
		}
	}
	modal, err := os.ReadFile("../../web/src/views/docker/components/ContainerLogsModal.vue")
	if err != nil {
		t.Fatalf("read logs modal: %v", err)
	}
	for _, want := range []string{
		"实时跟随", "时间戳", "自动滚动", "已切换为快照模式", "isDockerPermissionDenied",
	} {
		if !strings.Contains(string(modal), want) {
			t.Errorf("ContainerLogsModal.vue is missing %q", want)
		}
	}
}
