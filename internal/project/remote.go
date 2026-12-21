package project

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
)

// NormalizeRemote turns a Git remote into host/path, so that
// git@github.com:acme/x.git and https://github.com/acme/x compare equal
// as github.com/acme/x. Users, passwords and ports are dropped, the host
// is lowercased and a trailing .git or / is removed. Local paths are not
// remotes and return an error.
func NormalizeRemote(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("the remote is empty")
	}
	var host, p string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("the remote is not a valid URL: %w", err)
		}
		if u.Scheme == "file" {
			return "", errors.New("a file:// remote is a local path, not a network remote")
		}
		host, p = u.Hostname(), u.Path
	case isSCPLike(s):
		// [user@]host:path
		hostPart, rest, _ := strings.Cut(s, ":")
		if i := strings.LastIndex(hostPart, "@"); i >= 0 {
			hostPart = hostPart[i+1:]
		}
		host, p = hostPart, rest
	default:
		return "", errors.New("the remote is a local path, not a network remote")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	p = strings.Trim(path.Clean("/"+p), "/")
	p = strings.TrimSuffix(p, ".git")
	if host == "" || p == "" || p == "." {
		return "", errors.New("the remote has no host or repository path")
	}
	return host + "/" + p, nil
}

// isSCPLike reports the scp syntax [user@]host:path, as opposed to a local
// path. A colon after a slash, or a Windows drive letter, means a path.
func isSCPLike(s string) bool {
	i := strings.Index(s, ":")
	if i <= 0 {
		return false
	}
	if strings.Contains(s[:i], "/") {
		return false
	}
	if i == 1 { // C:\repo or C:/repo
		return false
	}
	return true
}

// MatchRemote reports whether a normalized remote matches an organization
// pattern such as github.com/acme/*. A trailing /* matches anything below,
// subgroups included; other wildcards follow path.Match. Case is ignored:
// GitHub and GitLab accept any, and missing a match would let an
// organization repository pass as personal.
func MatchRemote(pattern, remote string) bool {
	pattern = strings.ToLower(pattern)
	remote = strings.ToLower(remote)
	if prefix, ok := strings.CutSuffix(pattern, "/*"); ok {
		if strings.HasPrefix(remote, prefix+"/") {
			return true
		}
	}
	ok, err := path.Match(pattern, remote)
	return err == nil && ok
}

// StripCredentials removes user and password from a URL remote, so a token
// embedded in https://user:token@host/... is never written to disk. The
// scp syntax keeps its user (git@host:path), which is not a secret.
func StripCredentials(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	u.User = nil
	return u.String()
}

// OrganizationsFor returns, sorted, the organizations whose remote patterns
// match a normalized remote. patterns maps organization id to its patterns.
func OrganizationsFor(remote string, patterns map[string][]string) []string {
	var ids []string
	for id, ps := range patterns {
		for _, p := range ps {
			if MatchRemote(p, remote) {
				ids = append(ids, id)
				break
			}
		}
	}
	sort.Strings(ids)
	return ids
}
