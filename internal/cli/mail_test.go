package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// mailCourse is a course with the mail service, its preview project the
// current folder, and its mail service running in the fake.
func mailCourse(t *testing.T, l *laptop) (*fakePodman, string) {
	t.Helper()
	src := filepath.Join(l.places.Home, "courses", "mail-2027")
	if r := l.run("", "course", "new", src); r.code != 0 {
		t.Fatal(r.err)
	}
	spec := filepath.Join(src, course.SpecFile)
	text := strings.Replace(read(t, spec), "# [apps]\n# on = [\"n8n\", \"langflow\"]\n# from = \"2.0.0\"\n", "[apps]\non = [\"mail\"]\nfrom = \"2.0.0\"\n", 1)
	text = strings.Replace(text, "# port-offset = ", "port-offset = 3000\n# was ", 1)
	os.WriteFile(spec, []byte(text), 0o644)
	if r := l.run("", "course", "preview", src); r.code != 0 {
		t.Fatalf("preview: %s %s", r.out, r.err)
	}
	l.cwd = l.places.Preview("mail-2027")
	box := "kingo-pod-mail-2027-preview-mail"
	f := &fakePodman{ps: fmt.Sprintf(`[{"Names":["%s"],"State":"running","Labels":{"io.kp.course":"mail-2027-preview"}},`+
		`{"Names":["kingo-pod-mail-2027-preview-postgres"],"State":"running","Labels":{"io.kp.course":"mail-2027-preview"}}]`, box)}
	l.podman = f
	return f, box
}

func TestMailSwitches(t *testing.T) {
	l := newLaptop(t)
	f, box := mailCourse(t, l)
	f.mail = `{"address":"me@example.org","own":true}`
	// on only after yes; off at once
	if r := l.run("no\n", "mailbox", "organize", "on"); r.code != 0 || !strings.Contains(r.out, "Nothing changed.") || f.called("exec", box, "mailctl", "switch") != 0 {
		t.Errorf("no: %d %s %s %v", r.code, r.out, r.err, f.calls)
	}
	if r := l.run("yes\n", "mailbox", "organize", "on"); r.code != 0 || f.called("exec", box, "mailctl", "switch", "organize", "on") != 1 {
		t.Errorf("yes: %d %s %s %v", r.code, r.out, r.err, f.calls)
	}
	if r := l.run("", "mailbox", "drafts", "off"); r.code != 0 || f.called("exec", box, "mailctl", "switch", "drafts", "off") != 1 {
		t.Errorf("off: %d %s %v", r.code, r.err, f.calls)
	}
	if r := l.run("", "mailbox", "drafts", "maybe"); r.code != 2 {
		t.Errorf("maybe: %d %s", r.code, r.err)
	}
	// without a terminal and without words: the status
	if r := l.run("", "mailbox"); r.code != 0 || f.called("exec", box, "mailctl", "status") != 1 {
		t.Errorf("status: %d %s %v", r.code, r.err, f.calls)
	}
}

func TestMailSetup(t *testing.T) {
	l := newLaptop(t)
	f, box := mailCourse(t, l)
	f.mail = `{"address":"me@example.org","own":true}`
	if r := l.run("", "mailbox", "setup"); r.code != 2 || !strings.Contains(r.err, "--address") {
		t.Errorf("without an address: %d %s", r.code, r.err)
	}
	r := l.run("app-password\n", "mailbox", "setup", "--address", "me@example.org", "--own")
	want := "exec -i " + box + " mailctl config --address me@example.org --own --password-stdin --yes < app-password\n"
	if r.code != 0 || !slices.Contains(f.inputs, want) {
		t.Errorf("setup: %d %s %s %q", r.code, r.out, r.err, f.inputs)
	}
	// an own mailbox: the agent does not read its tables
	if !slices.ContainsFunc(f.calls, func(c []string) bool {
		return strings.Contains(strings.Join(c, " "), "REVOKE ALL ON ALL TABLES IN SCHEMA n8n_workshop_mail FROM agent")
	}) {
		t.Errorf("rights: %v", f.calls)
	}
	// the app password never on the command line
	for _, c := range f.calls {
		if strings.Contains(strings.Join(c, " "), "app-password") {
			t.Errorf("the password in %v", c)
		}
	}
}

func TestMailNeedsTheService(t *testing.T) {
	l := newLaptop(t)
	f, _ := mailCourse(t, l)
	f.ps = "[]"
	if r := l.run("", "mailbox", "status"); r.code == 0 || !strings.Contains(r.err, "the mail service is not running. Start the apps first: kp up") {
		t.Errorf("%d %s", r.code, r.err)
	}
}
