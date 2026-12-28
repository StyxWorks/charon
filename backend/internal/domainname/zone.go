package domainname

import (
	"strings"

	"golang.org/x/net/idna"
)

// MatchZone picks the zone filter for a domain: an exact zone first, then a wildcard zone, then a catch-all (a blank
// filter). Within each step the first filter wins. A filter is a comma-separated list, where "example.com" covers only
// that name and "*.example.com" covers it and everything below it. International names match in either form.
//
// A wildcard domain is matched by its parent. zone is the entry that matched, or the domain for a catch-all, without the
// "*." and in punycode. index is -1 when no filter matches.
func MatchZone(domain string, filters []string) (index int, zone string) {
	name, err := zoneName(domain)
	if err != nil {
		return -1, ""
	}
	name = strings.TrimPrefix(name, wildcardPrefix)

	catchAll, wildcard, wildcardZone := -1, -1, ""
	for i, filter := range filters {
		if strings.TrimSpace(filter) == "" {
			if catchAll < 0 {
				catchAll = i
			}
			continue
		}
		for _, raw := range strings.Split(filter, ",") {
			entry, err := zoneName(raw)
			if err != nil || entry == "" {
				continue
			}
			if entry == name {
				return i, entry
			}
			parent, isWildcard := strings.CutPrefix(entry, wildcardPrefix)
			if wildcard < 0 && isWildcard && (name == parent || strings.HasSuffix(name, "."+parent)) {
				wildcard, wildcardZone = i, parent
			}
		}
	}
	switch {
	case wildcard >= 0:
		return wildcard, wildcardZone
	case catchAll >= 0:
		return catchAll, name
	default:
		return -1, ""
	}
}

// zoneName returns the comparison form of a zone filter entry or domain: NormalizeDomain in punycode.
func zoneName(name string) (string, error) {
	return idna.ToASCII(NormalizeDomain(name))
}
