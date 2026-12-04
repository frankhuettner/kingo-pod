package course

import (
	"strings"
	"testing"
)

func TestCheckAddress(t *testing.T) {
	for _, s := range []string{
		"https://huettner.io/kingo-test/kingo-test.kp",
		"https://github.com/someone/abp/releases/latest/download/abp-fmba-2027.kp",
		"http://127.0.0.1:8765/c.kp", // the tests' server
	} {
		if got, err := CheckAddress(s); err != nil || got != s {
			t.Errorf("%s: %q %v", s, got, err)
		}
	}
	for s, want := range map[string]string{
		"http://a.b/c.kp":                     "does not start with https://",
		"http://127.0.0.1/c.kp":               "does not start with https://",
		"http://localhost:8/c.kp":             "does not start with https://",
		"file:///etc/passwd":                  "no address kingo pod can read",
		"https://uni.edu@evil.com/c.kp":       "a name and an @ before the server",
		"https://<where you upload it>/c.kgo": "no address kingo pod can read",
		"https://a.b/c d.kp":                  "no address kingo pod can read",
		ExampleAddress("abp-fmba-2027"):       "the example in the line kp course build gives",
		"https://WWW.Example.com/c.kp":        "the example in the line kp course build gives",
	} {
		if _, err := CheckAddress(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", s, err, want)
		}
	}
}
