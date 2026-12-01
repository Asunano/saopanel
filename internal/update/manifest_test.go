package update

import "testing"

func feed(versions ...Release) *Manifest {
	return &Manifest{Version: 1, GeneratedAt: "2026-12-01T00:00:00Z", Channel: "stable", Versions: versions}
}

func release(version string, arches ...string) Release {
	r := Release{Version: version, ReleasedAt: "2026-12-01T00:00:00Z", Notes: "notes " + version}
	r.Arch = map[string]Asset{}
	for _, arch := range arches {
		r.Arch[arch] = Asset{
			SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			URL:    "https://get.saopanel.com/stable/saopanel_" + version + "_linux_" + arch + ".tar.gz",
		}
	}
	return r
}

func TestManifestValidate(t *testing.T) {
	if err := feed(release("0.1.0", "amd64", "arm64")).Validate(); err != nil {
		t.Fatal(err)
	}
	bad := [](func() *Manifest){
		func() *Manifest { m := feed(release("0.1.0", "amd64")); m.Version = 2; return m },
		func() *Manifest { m := feed(release("0.1.0", "amd64")); m.Channel = "nightly"; return m },
		func() *Manifest { return feed() },
		func() *Manifest { return feed(release("0.1.0", "amd64"), release("0.1.0", "arm64")) },
		func() *Manifest { m := feed(release("dev", "amd64")); return m },
		func() *Manifest {
			m := feed(release("0.1.0", "amd64"))
			m.Versions[0].Arch["amd64"] = Asset{SHA256: "xyz", URL: "https://example.com/x"}
			return m
		},
	}
	for i, fn := range bad {
		if err := fn().Validate(); err == nil {
			t.Fatalf("invalid manifest %d was accepted", i)
		}
	}
}

func TestAnalyzeSelectsHighestCompatibleRelease(t *testing.T) {
	m := feed(
		release("0.2.0", "amd64"),
		release("0.3.0", "arm64"),
		release("0.1.5", "amd64", "arm64"),
	)
	got := Analyze(m, "stable", "0.1.0", "amd64")
	if !got.Available || got.Latest != "0.2.0" {
		t.Fatalf("analysis = %+v", got)
	}
	if got.Release == nil || got.Release.Arch["amd64"].SHA256 == "" {
		t.Fatalf("release/assets missing: %+v", got.Release)
	}
}

func TestAnalyzeSameVersionAndDowngrade(t *testing.T) {
	m := feed(release("1.0.0", "amd64"))
	if got := Analyze(m, "stable", "1.0.0", "amd64"); got.Available || got.Reason != "up_to_date" {
		t.Fatalf("same version = %+v", got)
	}
	got := Analyze(m, "stable", "2.0.0", "amd64")
	if !got.DowngradeBlocked || got.Available || got.Reason != "downgrade_blocked" {
		t.Fatalf("downgrade = %+v", got)
	}
}

func TestAnalyzeRejectsChannelAndMissingArch(t *testing.T) {
	m := feed(release("1.0.0", "amd64"))
	if got := Analyze(m, "beta", "0.1.0", "amd64"); got.Reason != "channel_mismatch" {
		t.Fatalf("channel = %+v", got)
	}
	if got := Analyze(m, "stable", "0.1.0", "armv7"); got.Reason != "no_asset_for_arch" {
		t.Fatalf("arch = %+v", got)
	}
}
