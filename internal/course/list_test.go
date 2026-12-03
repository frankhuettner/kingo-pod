package course

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestList(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	entry := Entry("abp-fmba-2027", "Applied Business Project", "https://huettner.io/kingo/abp-fmba-2027.kingo", key)
	l, err := ParseList([]byte("format = 1\n\n" + entry))
	if err != nil {
		t.Fatalf("%v\n%s", err, entry)
	}
	c := l.Find("abp-fmba-2027")
	if c == nil || c.Title != "Applied Business Project" || c.Address != "https://huettner.io/kingo/abp-fmba-2027.kingo" || c.Key != key {
		t.Errorf("%+v", l)
	}
	if l.Find("other") != nil {
		t.Error("a course that is not listed")
	}
	for text, want := range map[string]string{
		"format = 1\n[courses.Bad]\ntitle = \"x\"\naddress = \"https://a.b/c.kingo\"\nkey = \"" + key + "\"\n":   "no name of a course",
		"format = 1\n[courses.abc]\ntitle = \"x\"\naddress = \"http://a.b/c.kingo\"\nkey = \"" + key + "\"\n":    "does not start with https://",
		"format = 1\n[courses.abc]\ntitle = \"x\"\naddress = \"https://u@a.b/c.kingo\"\nkey = \"" + key + "\"\n": "a name and an @ before the server",
		"format = 1\n[courses.abc]\ntitle = \" \"\naddress = \"https://a.b/c.kingo\"\nkey = \"" + key + "\"\n":   "the title of abc",
		"format = 1\n[courses.abc]\ntitle = \"x\"\naddress = \"https://a.b/c.kingo\"\nkey = \"AAAA\"\n":          "the key of abc",
		"format = 1\n[courses.abc]\ntitle = \"x\"\nwhat = 1\n":                                                   "damaged",
		"[courses.abc]\ntitle = \"x\"\n": "names no format",
	} {
		if _, err := ParseList([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
	// a later format, also with fields this kingo does not know
	for _, text := range []string{"format = 2\n", "format = 2\n[courses.abc]\nmirror = \"x\"\n"} {
		if _, err := ParseList([]byte(text)); !errors.Is(err, ErrNewerList) {
			t.Errorf("%q: %v", text, err)
		}
	}
}
