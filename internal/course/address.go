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
		return "", fmt.Errorf("%q is no address kingo can read. A course's address looks like https://example.edu/abp-fmba-2027.kingo", s)
	case u.User != nil:
		return "", fmt.Errorf("%s has a name and an @ before the server; kingo takes no such address, as it can lead elsewhere than it seems", u.Redacted())
	case u.Scheme == "https":
	case u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "":
	default:
		return "", fmt.Errorf("%s does not start with https://. kingo gets courses over https only", s)
	}
	return u.String(), nil
}
