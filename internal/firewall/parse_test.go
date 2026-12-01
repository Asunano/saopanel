package firewall

import "testing"

// Real ufw >= 0.35 status numbered output: comments render at the end of the
// row as "# comment". Older ufw builds are rejected by the version gate.
const statusFixture = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere                   # ssh
[ 2] 80/tcp                     ALLOW IN    203.0.113.4                # saopanel:0123456789abcdef
[ 3] 443/tcp                    DENY IN     Anywhere (v6)              # saopanel:fedcba9876543210
[ 4] 8080/tcp (v6)              ALLOW IN    Anywhere (v6)              # saopanel:aaaaaaaaaaaaaaaa
[ 5] 9000/tcp                   ALLOW IN    Anywhere                   # saopanel:NOTHEX
`

func TestParseOnlyMarkedRules(t *testing.T) {
	if got := parseUFWStatus("Status: inactive\n"); got != "inactive" {
		t.Fatalf("status = %q", got)
	}
	rules, warnings := parseUFWStatusNumbered(statusFixture)
	if len(rules) != 3 {
		t.Fatalf("rules = %+v warnings=%v", rules, warnings)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v", warnings)
	}
	first := rules[0]
	if first.Number != 2 || first.ID != testRuleID || first.Action != "allow" ||
		first.Proto != "tcp" || first.Port != 80 || first.Source != "203.0.113.4" ||
		first.Direction != "IN" {
		t.Fatalf("first = %+v", first)
	}
	if rules[1].Source != "any" || rules[1].Action != "deny" || rules[1].Port != 443 {
		t.Fatalf("second = %+v", rules[1])
	}
	if rules[2].Port != 8080 || rules[2].Source != "any" {
		t.Fatalf("third = %+v", rules[2])
	}
}

func TestParseIgnoresUnmarkedUserRules(t *testing.T) {
	rules, warnings := parseUFWStatusNumbered(
		"[ 1] 22/tcp ALLOW IN Anywhere # operator ssh\n" +
			"[ 2] 3306/tcp ALLOW IN 10.0.0.1 # database\n")
	if len(rules) != 0 || len(warnings) != 0 {
		t.Fatalf("rules=%+v warnings=%v", rules, warnings)
	}
}
