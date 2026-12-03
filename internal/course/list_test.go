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
	l, err := ParseList([]byte("format = 1\n\n"+entry), false)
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
	// an entry kingo cannot take goes, with why; the others stay (code
	// review of step 5)
	good := "[courses.good]\ntitle = \"x\"\naddress = \"https://a.b/g.kingo\"\nkey = \"" + key + "\"\n"
	for text, want := range map[string]string{
		"[courses.Bad]\ntitle = \"x\"\naddress = \"https://a.b/c.kingo\"\nkey = \"" + key + "\"\n":                   "no name of a course",
		"[courses.abc]\ntitle = \"x\"\naddress = \"http://a.b/c.kingo\"\nkey = \"" + key + "\"\n":                    "does not start with https://",
		"[courses.abc]\ntitle = \"x\"\naddress = \"http://127.0.0.1:8/c.kingo\"\nkey = \"" + key + "\"\n":            "does not start with https://",
		"[courses.abc]\ntitle = \"x\"\naddress = \"https://u@a.b/c.kingo\"\nkey = \"" + key + "\"\n":                 "a name and an @ before the server",
		"[courses.abc]\ntitle = \"x\"\naddress = \"https://<where you upload it>/c.kingo\"\nkey = \"" + key + "\"\n": "no address kingo can read",
		"[courses.abc]\ntitle = \" \"\naddress = \"https://a.b/c.kingo\"\nkey = \"" + key + "\"\n":                   "the title of abc",
		"[courses.abc]\ntitle = \"x\"\naddress = \"https://a.b/c.kingo\"\nkey = \"AAAA\"\n":                          "the key of abc",
		"[courses.abc]\ntitle = \"x\"\nmirror = 1\n":                                                                 "the address of abc",
	} {
		l, err := ParseList([]byte("format = 1\n"+good+text), false)
		if err != nil || len(l.Courses) != 1 || l.Find("good") == nil || len(l.Bad) != 1 || !strings.Contains(l.Bad[0], want) {
			t.Errorf("%q: %+v %v, want %q", text, l, err, want)
		}
	}
	if _, err := ParseList([]byte("[courses.abc]\ntitle = \"x\"\n"), false); err == nil || !strings.Contains(err.Error(), "names no format") {
		t.Errorf("no format: %v", err)
	}
	// a course on this laptop only in a list on this laptop: the tests'
	local := "format = 1\n[courses.abc]\ntitle = \"x\"\naddress = \"http://127.0.0.1:8/c.kingo\"\nkey = \"" + key + "\"\n"
	if l, err := ParseList([]byte(local), true); err != nil || l.Find("abc") == nil {
		t.Errorf("a local list: %+v %v", l, err)
	}
	// a later format, also with fields this kingo does not know
	for _, text := range []string{"format = 2\n", "format = 2\n[courses.abc]\nmirror = \"x\"\n"} {
		if _, err := ParseList([]byte(text), false); !errors.Is(err, ErrNewerList) {
			t.Errorf("%q: %v", text, err)
		}
	}
}
