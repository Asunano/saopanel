package update

import "testing"

func TestParseVersion(t *testing.T) {
	for _, raw := range []string{"1.2.3", "v1.2.3", "0.1.0-local-20261201", "2.0.0-rc.1+build.9"} {
		if _, err := ParseVersion(raw); err != nil {
			t.Fatalf("ParseVersion(%q): %v", raw, err)
		}
	}
	for _, raw := range []string{"", "dev", "1.2.3.4", "1.x.0", "v"} {
		if _, err := ParseVersion(raw); err == nil {
			t.Fatalf("ParseVersion(%q) was accepted", raw)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"0.2.0", "0.1.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0-rc.2", "1.0.0-rc.1", 1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.0.0-1", "1.0.0-alpha", -1},
		{"v1.1.0+build", "1.1.0", 0},
	}
	for _, tc := range cases {
		a, err := ParseVersion(tc.a)
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseVersion(tc.b)
		if err != nil {
			t.Fatal(err)
		}
		if got := Compare(a, b); got != tc.want {
			t.Fatalf("Compare(%s, %s) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
