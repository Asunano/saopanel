package dockerbackup

// Port override tests: the rewrite must change exactly the host token of the
// mapping it was asked to move, in every compose spelling, and must leave every
// other byte of the file alone.

import (
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

const overrideDoc = `# demo compose: comments, quoting and order are the user's
services:
  web:
    image: nginx:1.27
    ports:
      - "8090:80"            # public
      - 8091:81
      - 127.0.0.1:8092:82/udp
      - "8000-8002:8000-8002"
      - target: 80
        published: 8093
        protocol: udp
  db:
    image: postgres:16
    ports: ["8095:5432", "8096:5432"]
`

func overridePlan(t *testing.T, items []composePort,
	reqs []protocol.DockerBackupPortOverride) []appliedPortOverride {
	t.Helper()
	plan, err := resolvePortOverrides(items, reqs)
	if err != nil {
		t.Fatalf("resolvePortOverrides: %v", err)
	}
	return plan
}

func rewriteForTest(t *testing.T, doc string, reqs []protocol.DockerBackupPortOverride) string {
	t.Helper()
	items, err := parseComposePorts([]byte(doc), composeMainFile)
	if err != nil {
		t.Fatalf("parseComposePorts: %v", err)
	}
	out, err := rewriteComposePorts([]byte(doc), composeMainFile, overridePlan(t, items, reqs))
	if err != nil {
		t.Fatalf("rewriteComposePorts: %v", err)
	}
	return string(out)
}

func TestRewriteComposePortsEverySpelling(t *testing.T) {
	want := overrideDoc
	for old, new := range map[string]string{
		`"8090:80"`:             `"18090:80"`,
		`8091:81`:               `18091:81`,
		`127.0.0.1:8092:82/udp`: `127.0.0.1:18092:82/udp`,
		`"8000-8002:8000-8002"`: `"19000-19002:8000-8002"`,
		"published: 8093":       "published: 18093",
		`"8095:5432"`:           `"18095:5432"`,
	} {
		if !strings.Contains(want, old) {
			t.Fatalf("fixture misses %q", old)
		}
		want = strings.Replace(want, old, new, 1)
	}
	got := rewriteForTest(t, overrideDoc, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "18090"},
		{Service: "web", Old: "8091:81", New: "18091:81"},
		{Service: "web", Old: "8092", New: "18092"},
		{Service: "web", Old: "8000-8002", New: "19000-19002"},
		{Service: "web", Old: "8093", New: "18093"},
		{Service: "db", Old: "8095", New: "18095"},
	})
	if got != want {
		t.Fatalf("rewrite changed more than the host tokens:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestRewriteComposePortsWithoutPlanIsIdentity(t *testing.T) {
	items, err := parseComposePorts([]byte(overrideDoc), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rewriteComposePorts([]byte(overrideDoc), composeMainFile, nil)
	if err != nil {
		t.Fatalf("rewriteComposePorts: %v", err)
	}
	if string(got) != overrideDoc {
		t.Fatal("a file without a plan must be returned unchanged")
	}
	if len(items) != 7 {
		t.Fatalf("fixture port count = %d", len(items))
	}
}

func TestRewriteComposePortsCountsCharactersNotBytes(t *testing.T) {
	doc := "services:\n  前端: {ports: [\"8090:80\"]}\n"
	got := rewriteForTest(t, doc, []protocol.DockerBackupPortOverride{
		{Service: "前端", Old: "8090", New: "18090"},
	})
	if got != strings.Replace(doc, `"8090:80"`, `"18090:80"`, 1) {
		t.Fatalf("rewrite = %q", got)
	}
}

func TestRewriteComposePortsRefusesUnmatchedTarget(t *testing.T) {
	items, err := parseComposePorts([]byte(overrideDoc), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rewriteComposePorts([]byte(overrideDoc), composeMainFile,
		[]appliedPortOverride{{File: composeMainFile, Service: "web",
			Proto: "tcp", Container: "80", Old: "9999", New: "19999"}})
	if !isInvalid(err) {
		t.Fatalf("error = %v", err)
	}
	if items[0].Service != "web" {
		t.Fatalf("fixture order changed: %+v", items[0])
	}
}

func TestParsePortSpecForms(t *testing.T) {
	good := map[string]portSpec{
		"8090":        {hostRaw: "8090"},
		"8090:80":     {hostRaw: "8090", container: "80"},
		"8090:80/udp": {hostRaw: "8090", container: "80", proto: "udp"},
		" 8000-8002 ": {hostRaw: "8000-8002"},
		"8090:80/tcp": {hostRaw: "8090", container: "80", proto: "tcp"},
		"1":           {hostRaw: "1"},
		"65535:65535": {hostRaw: "65535", container: "65535"},
	}
	for raw, want := range good {
		got, err := parsePortSpec(raw, "old")
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%q = %+v, want %+v", raw, got, want)
		}
	}
	for _, raw := range []string{"", "0", "65536", "8090:80:90", "8090/sctp",
		"127.0.0.1:8090", "9000-8000", "abc"} {
		if _, err := parsePortSpec(raw, "old"); !isInvalid(err) {
			t.Fatalf("%q: error = %v", raw, err)
		}
	}
}

func TestResolvePortOverridesAmbiguousAndUnmatched(t *testing.T) {
	doc := `services:
  web:
    ports: ["8090:80"]
  other:
    ports: ["8090:81"]
`
	items, err := parseComposePorts([]byte(doc), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolvePortOverrides(items, []protocol.DockerBackupPortOverride{
		{Old: "8090", New: "18090"},
	})
	if !isInvalid(err) || !strings.Contains(err.Error(), "多个") {
		t.Fatalf("ambiguous error = %v", err)
	}
	_, err = resolvePortOverrides(items, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8099", New: "18090"},
	})
	if !isInvalid(err) || !strings.Contains(err.Error(), "8090:80") {
		t.Fatalf("unmatched error = %v", err)
	}
	_, err = resolvePortOverrides(items, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "18090"},
		{Service: "web", Old: "8090", New: "18091"},
	})
	if !isInvalid(err) {
		t.Fatalf("duplicate target error = %v", err)
	}
	_, err = resolvePortOverrides(items, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "18090"},
		{Service: "web", Old: "8090", New: "18091:99"},
	})
	if !isInvalid(err) {
		t.Fatalf("container mismatch error = %v", err)
	}
	_, err = resolvePortOverrides(items, []protocol.DockerBackupPortOverride{
		{File: "docker-compose.yml", Old: "8090", New: "18090"},
	})
	if !isInvalid(err) {
		t.Fatalf("unknown file error = %v", err)
	}
}

func TestApplyPortOverridesMarksRewritten(t *testing.T) {
	items, err := parseComposePorts([]byte(overrideDoc), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	plan := overridePlan(t, items, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "18090"},
	})
	effective := applyPortOverrides(items, plan)
	rewritten := 0
	for _, item := range effective {
		if item.rewritten {
			rewritten++
		}
	}
	if rewritten != 1 {
		t.Fatalf("rewritten = %d", rewritten)
	}
	if items[0].rewritten || items[0].HostRaw != "8090" {
		t.Fatal("the bundle's own port set was modified")
	}
	conflicts := duplicatePortConflicts(expandPorts(effective))
	if len(conflicts) != 0 {
		t.Fatalf("unexpected duplicate conflicts = %+v", conflicts)
	}
}

// TestDuplicatePortConflictsOnlyForOverrides: a collision this restore
// introduced is refused; one the bundle already had is compose's own business.
func TestDuplicatePortConflictsOnlyForOverrides(t *testing.T) {
	doc := `services:
  web:
    ports: ["8090:80"]
  db:
    ports: ["18090:5432"]
`
	items, err := parseComposePorts([]byte(doc), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	plan := overridePlan(t, items, []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "18090"},
	})
	conflicts := duplicatePortConflicts(expandPorts(applyPortOverrides(items, plan)))
	if len(conflicts) != 1 || conflicts[0].Name != "0.0.0.0:18090/tcp" ||
		!strings.Contains(conflicts[0].Detail, "web") ||
		!strings.Contains(conflicts[0].Detail, "db") {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	duplicate := `services:
  web:
    ports: ["9000:80"]
  db:
    ports: ["9000:5432"]
`
	existing, err := parseComposePorts([]byte(duplicate), composeMainFile)
	if err != nil {
		t.Fatal(err)
	}
	if got := duplicatePortConflicts(expandPorts(existing)); len(got) != 0 {
		t.Fatalf("pre-existing duplicate reported: %+v", got)
	}
}
