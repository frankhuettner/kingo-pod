// Package version holds kingo's version. Release builds set it from the
// VERSION file with -ldflags "-X …/internal/version.Version=…" (scripts/build.sh).
package version

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// Version is "dev" in a plain `go build` or `go run`.
var Version = "dev"

// Compare compares two versions as Semantic Versioning 2.0.0 does
// (semver.org, item 11): -1 if a is older than b, 0 if equal, 1 if newer.
// A pre-release is older than its release: 2.0.0-rc.1 < 2.0.0-rc.2 < 2.0.0.
func Compare(a, b string) (int, error) {
	pa, err := parse(a)
	if err != nil {
		return 0, err
	}
	pb, err := parse(b)
	if err != nil {
		return 0, err
	}
	for i := range 3 {
		if c := cmp.Compare(pa.core[i], pb.core[i]); c != 0 {
			return c, nil
		}
	}
	switch {
	case len(pa.pre) == 0 && len(pb.pre) == 0:
		return 0, nil
	case len(pa.pre) == 0:
		return 1, nil
	case len(pb.pre) == 0:
		return -1, nil
	}
	for i := 0; i < len(pa.pre) && i < len(pb.pre); i++ {
		if c := cmpPart(pa.pre[i], pb.pre[i]); c != 0 {
			return c, nil
		}
	}
	return cmp.Compare(len(pa.pre), len(pb.pre)), nil
}

// Pre reports whether v is a pre-release, such as 2.0.0-rc.6.
func Pre(v string) bool {
	p, err := parse(v)
	return err == nil && len(p.pre) > 0
}

// Valid reports whether v is a version Compare understands.
func Valid(v string) bool {
	_, err := parse(v)
	return err == nil
}

type parsed struct {
	core [3]int
	pre  []string
}

func parse(v string) (parsed, error) {
	var p parsed
	bad := fmt.Errorf("%q is not a version like 2.0.0 or 2.0.0-rc.1", v)
	v, build, hasBuild := strings.Cut(v, "+") // build metadata does not count
	if hasBuild && !identifiers(build) {
		return p, bad
	}
	core, pre, hasPre := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return p, bad
	}
	for i, s := range parts {
		n, err := number(s)
		if err != nil {
			return p, bad
		}
		p.core[i] = n
	}
	if hasPre {
		if !identifiers(pre) {
			return p, bad
		}
		p.pre = strings.Split(pre, ".")
		for _, s := range p.pre {
			if strings.Trim(s, "0123456789") == "" && len(s) > 1 && s[0] == '0' {
				return p, bad // a number with a leading zero (semver.org, item 9)
			}
		}
	}
	return p, nil
}

// identifiers reports whether s is dot-separated, non-empty parts of
// [0-9A-Za-z-] (semver.org, items 9 and 10).
func identifiers(s string) bool {
	for _, part := range strings.Split(s, ".") {
		if part == "" || strings.Trim(part, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-") != "" {
			return false
		}
	}
	return true
}

// number reads a numeric part; semver allows no leading zero.
func number(s string) (int, error) {
	if s == "" || len(s) > 1 && s[0] == '0' || strings.Trim(s, "0123456789") != "" {
		return 0, strconv.ErrSyntax
	}
	return strconv.Atoi(s)
}

// cmpPart compares two parts of a pre-release: numbers by value, other
// parts as text, and a number before a word.
func cmpPart(a, b string) int {
	na, ea := number(a)
	nb, eb := number(b)
	switch {
	case ea == nil && eb == nil:
		return cmp.Compare(na, nb)
	case ea == nil:
		return -1
	case eb == nil:
		return 1
	}
	return strings.Compare(a, b)
}
