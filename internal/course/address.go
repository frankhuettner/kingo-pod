package course

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// CheckAddress checks the address of a course file: https only, and
// without a name before an @ (https://uni.edu@evil.com/ goes to evil.com);
// http only on this laptop (127.0.0.1 with a port), for the tests (plan of
// step 3, "Adressen"). It returns the address as kingo uses it.
func CheckAddress(s string) (string, error) {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Host == "" || u.Opaque != "" || strings.ContainsFunc(s, unicode.IsControl) || strings.ContainsAny(s, " \\"):
		return "", fmt.Errorf("%q is no address kingo-pod can read. A course's address looks like https://example.edu/abp-fmba-2027.kp", s)
	case u.User != nil:
		return "", fmt.Errorf("%s has a name and an @ before the server. kingo-pod does not take such an address, because it can lead somewhere else than it seems to", u.Redacted())
	case isExample(u.Hostname()):
		return "", fmt.Errorf("%s is the example in the line kp course build gives, not a course's address. Ask your teacher for the course's address", s)
	case u.Scheme == "https":
	case u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "":
	default:
		return "", fmt.Errorf("%s does not start with https://. kingo-pod gets courses over https only", s)
	}
	return u.String(), nil
}

// ExampleAddress is the address in the line kingo course build gives; the
// teacher puts the file's address in its place (Frank, 4 Dec 2026: "nimm
// example.com/..."). CheckAddress refuses it, so a line passed on
// unchanged says so.
func ExampleAddress(course string) string {
	return "https://example.com/" + course + ".kp"
}

func isExample(host string) bool {
	host = strings.ToLower(host)
	return host == "example.com" || strings.HasSuffix(host, ".example.com")
}
