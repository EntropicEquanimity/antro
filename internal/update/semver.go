package update

import (
	"strconv"
	"strings"
)

// Version is a parsed semantic version such as v0.2.0 or v0.2.0-beta.1.
type Version struct {
	Major, Minor, Patch int
	Pre                 string // after "-", empty for a release
	Raw                 string
}

// ParseVersion reads "v1.2.3", "1.2.3", "1.2.3-pre" and "1.2.3-pre+build"
// (build metadata is ignored). ok is false for anything else, such as "dev".
func ParseVersion(s string) (Version, bool) {
	v := Version{Raw: s}
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		s, v.Pre = s[:i], s[i+1:]
		if v.Pre == "" {
			return v, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	nums := [3]*int{&v.Major, &v.Minor, &v.Patch}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return v, false
		}
		*nums[i] = n
	}
	return v, true
}

// Prerelease reports whether v is a pre-release.
func (v Version) Prerelease() bool { return v.Pre != "" }

// Less reports whether v comes before w, following semver precedence.
func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	if v.Patch != w.Patch {
		return v.Patch < w.Patch
	}
	switch {
	case v.Pre == w.Pre:
		return false
	case v.Pre == "":
		return false // a release comes after its pre-releases
	case w.Pre == "":
		return true
	}
	a, b := strings.Split(v.Pre, "."), strings.Split(w.Pre, ".")
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		na, ea := strconv.Atoi(a[i])
		nb, eb := strconv.Atoi(b[i])
		switch {
		case ea == nil && eb == nil:
			return na < nb
		case ea == nil:
			return true // numbers sort before words
		case eb == nil:
			return false
		}
		return a[i] < b[i]
	}
	return len(a) < len(b)
}
