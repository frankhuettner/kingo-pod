package block

import (
	"strings"
	"testing"
)

const s, e = "# >>> k >>>", "# <<< k <<<"

func TestSet(t *testing.T) {
	for _, c := range []struct{ name, text, body, want string }{
		{"new file", "", "a\n", s + "\na\n" + e + "\n"},
		{"after the student's lines", "mine", "a", "mine\n\n" + s + "\na\n" + e + "\n"},
		{"replaced in place", "x\n" + s + "\nold\n" + e + "\ny\n", "new\n", "x\n" + s + "\nnew\n" + e + "\ny\n"},
		{"taken out with its blank line", "mine\n\n" + s + "\na\n" + e + "\n", "", "mine\n"},
		{"taken out in the middle", "x\n" + s + "\na\n" + e + "\ny\n", "", "x\ny\n"},
		{"nothing to take out", "mine\n", "", "mine\n"},
		{"marks with Windows line ends", "x\r\n" + s + "\r\nold\r\n" + e + "\r\n", "new\n", "x\r\n" + s + "\nnew\n" + e + "\n"},
	} {
		got, err := Set(c.text, s, e, c.body)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, bad := range []string{s + "\n", e + "\n", e + "\n" + s + "\n", s + "\n" + s + "\n" + e + "\n", s + "\n" + e + "\n" + e + "\n"} {
		if _, err := Set(bad, s, e, "a"); err == nil {
			t.Errorf("no error for %q", bad)
		}
	}
}

func TestGet(t *testing.T) {
	body, ok, err := Get("x\n"+s+"\na\nb\n"+e+"\n", s, e)
	if err != nil || !ok || body != "a\nb\n" {
		t.Errorf("%q %v %v", body, ok, err)
	}
	if _, ok, err := Get("x\n", s, e); ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	if _, _, err := Get(s+"\n", s, e); err == nil || !strings.Contains(err.Error(), "without") {
		t.Errorf("%v", err)
	}
}
