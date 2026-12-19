package site

import (
	"regexp"
	"strconv"
	"strings"
)

// domainIPv4 matches a dotted-numeric address candidate; validDomainOrIP then
// checks each octet. A dotted-numeric string that is not a valid IPv4 is a typo
// rather than a hostname (999.1.1.1 must not slip through as a DNS name).
var domainIPv4 = regexp.MustCompile(`^\d+(?:\.\d+){3}$`)

var domainNumericDots = regexp.MustCompile(`^\d+(?:\.\d+)+$`)

func validDomainOrIP(d string) bool {
	if domainIPv4.MatchString(d) {
		for _, part := range strings.Split(d, ".") {
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 || n > 255 || strconv.Itoa(n) != part {
				return false
			}
		}
		return true
	}
	if domainNumericDots.MatchString(d) {
		return false
	}
	return domainPattern.MatchString(d)
}

// MaxSiteIDLen is the longest site id: a full DNS name (253 ASCII chars) or an
// IPv4 literal. Site ids are derived from the primary domain themselves, so
// the id is the domain (dots preserved), not a hyphenated slug.
const MaxSiteIDLen = 253

// ValidSiteID reports whether id can name a site. It accepts a lowercase
// hostname (single label or dotted domain) or a valid IPv4 literal; "." and
// ".." are impossible because the first character must be alphanumeric.
func ValidSiteID(id string) bool {
	if len(id) == 0 || len(id) > MaxSiteIDLen {
		return false
	}
	return validDomainOrIP(id)
}
