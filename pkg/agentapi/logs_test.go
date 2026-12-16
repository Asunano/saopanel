package agentapi

import (
	"encoding/json"
	"testing"
)

func TestLogSourcesGolden(t *testing.T) {
	raw, err := json.Marshal(LogSources{Sources: []LogSource{
		{ID: "site:blog.access.log", Kind: "file", Title: "blog.access.log", SiteID: "blog", Stream: "access"},
		{ID: "app:worker.log", Kind: "file", Title: "worker.log"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"sources":[{"id":"site:blog.access.log","kind":"file","title":"blog.access.log","site_id":"blog","stream":"access"},{"id":"app:worker.log","kind":"file","title":"worker.log"}]}`
	if string(raw) != want {
		t.Fatalf("log sources drifted: got %s, want %s", raw, want)
	}
}

func TestLogTailGolden(t *testing.T) {
	raw, err := json.Marshal(LogTail{
		Source: "site:blog.access.log", Lines: []string{"a", "b"}, Count: 2, Size: 99,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"source":"site:blog.access.log","lines":["a","b"],"count":2,"size":99}`
	if string(raw) != want {
		t.Fatalf("log tail drifted: got %s, want %s", raw, want)
	}
}

func TestLogQueryGolden(t *testing.T) {
	raw, err := json.Marshal(LogQuery{
		Source: "app:x.log", Grep: "ERR", Lines: []string{"ERR x"}, Count: 1, Size: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"source":"app:x.log","grep":"ERR","lines":["ERR x"],"count":1,"size":10}`
	if string(raw) != want {
		t.Fatalf("log query drifted: got %s, want %s", raw, want)
	}
}
