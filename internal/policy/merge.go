package policy

import (
	"regexp"
	"strings"
)

// merge combines the current value of a policy key with what the next
// layer asks for. excess is the part of next that would widen the current
// limit and is discarded, or nil. There is one case per rule of the schema.
func merge(k Key, cur, next any) (out, excess any) {
	stricter := false // for scalars: next restricts at least as much as cur
	switch k.Merge {
	case MergeIntersection:
		return intersect(k, cur.([]string), next.([]string))
	case MergeUnion:
		return normalize(k, append(append([]string{}, cur.([]string)...), next.([]string)...)), nil
	case MergeMin:
		stricter = next.(int) <= cur.(int)
	case MergeMax, MergeStrictest:
		stricter = rank(k, next.(string)) >= rank(k, cur.(string))
	case MergeTrueWins:
		stricter = next.(bool) || !cur.(bool)
	case MergeFalseWins:
		stricter = !next.(bool) || cur.(bool)
	}
	if stricter {
		return next, nil
	}
	return cur, next
}

// intersect returns what both lists allow. Between a wildcard and
// something it covers, the narrower one stays.
func intersect(k Key, cur, next []string) (out, excess any) {
	covers := func(p, s string) bool { return p == s }
	if k.Kind == KindHostList {
		covers = hostCovers
	}
	both, extra := []string{}, []string{}
	for _, c := range cur {
		for _, n := range next {
			if covers(n, c) {
				both = append(both, c)
			} else if covers(c, n) {
				both = append(both, n)
			}
		}
	}
	for _, n := range next {
		allowed := false
		for _, c := range cur {
			allowed = allowed || covers(c, n)
		}
		if !allowed {
			extra = append(extra, n)
		}
	}
	if len(extra) > 0 {
		excess = extra
	}
	return normalize(k, both), excess
}

// A host is an exact name or *.domain, which covers the subdomains but not
// the domain itself.
var hostRe = regexp.MustCompile(`(?i)^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// HostAllowed reports whether a list of network.allowed_hosts admits host.
func HostAllowed(patterns []string, host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, p := range patterns {
		if host != "" && !strings.HasPrefix(host, "*") && hostCovers(p, host) {
			return true
		}
	}
	return false
}

// hostCovers reports whether pattern p admits everything h admits.
func hostCovers(p, h string) bool {
	if p == h {
		return true
	}
	domain, wildcard := strings.CutPrefix(p, "*")
	return wildcard && strings.HasSuffix(strings.TrimPrefix(h, "*."), domain)
}
