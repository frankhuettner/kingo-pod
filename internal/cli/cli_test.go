package cli

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/logx"
	"github.com/frankhuettner/kingo-pod/v2/internal/places"
)

type result struct {
	code     int
	out, err string
	log      string
}

func run(t *testing.T, args []string, extra ...*cobra.Command) result {
	t.Helper()
	p, err := places.From(t.TempDir(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	log, closeLog := logx.Open(p.LogFile())
	var out, errb bytes.Buffer
	a := &App{In: strings.NewReader(""), Out: &out, Err: &errb, Getenv: func(string) string { return "" }, Places: p, Log: log,
		HTTP: localOnly(http.DefaultClient), OpenRouterURL: "http://127.0.0.1:1/none", Now: time.Now,
		DiskEncrypted: func(context.Context) keys.Disk { return keys.Disk{Known: true, Encrypted: true} }}
	code := a.Run(args, extra...)
	closeLog()
	data, _ := os.ReadFile(p.LogFile())
	return result{code, out.String(), errb.String(), string(data)}
}

func TestVersion(t *testing.T) {
	r := run(t, []string{"--version"})
	if r.code != 0 || r.out != "kingo-pod dev\n" {
		t.Errorf("code %d, out %q, err %q", r.code, r.out, r.err)
	}
}

func TestBareKingoShowsHelp(t *testing.T) {
	bare := run(t, nil)
	help := run(t, []string{"help"})
	if bare.code != 0 || help.code != 0 {
		t.Fatalf("codes %d %d", bare.code, help.code)
	}
	if bare.out != help.out {
		t.Errorf("bare kingo-pod and kp help differ:\n%s\n---\n%s", bare.out, help.out)
	}
	for _, want := range []string{"kingo-pod dev · ", "kp help", "More: kp help all"} {
		if !strings.Contains(help.out, want) {
			t.Errorf("help lacks %q:\n%s", want, help.out)
		}
	}
	if strings.Contains(help.out, "completion") {
		t.Errorf("help shows cobra's completion command:\n%s", help.out)
	}
	if !strings.Contains(help.out, "Start an agent in your project:\n  kpc     start Claude Code with your API key\n") || strings.Contains(help.out, "kp kpcy") || strings.Contains(help.out, "sandbox-exec") {
		t.Errorf("help shows the shortcuts wrongly:\n%s", help.out)
	}
}

func TestHelpLevels(t *testing.T) {
	student := &cobra.Command{Use: "panel", Short: "what runs and where", Annotations: map[string]string{levelKey: Student}, Run: func(*cobra.Command, []string) {}}
	more := &cobra.Command{Use: "journal", Short: "what the apps wrote", Run: func(*cobra.Command, []string) {}}
	teacher := &cobra.Command{Use: "course", Short: "make a course", Annotations: map[string]string{levelKey: Teacher}, Run: func(*cobra.Command, []string) {}}
	kc := &cobra.Command{Use: "kpc", Hidden: true, Run: func(*cobra.Command, []string) {}}

	short := run(t, []string{"help"}, student, more, teacher, kc).out
	if !strings.Contains(short, "kp panel") || strings.Contains(short, "kp journal") || strings.Contains(short, "kp doctor") || strings.Contains(short, "kp course") {
		t.Errorf("kp help:\n%s", short)
	}
	if !strings.Contains(short, "  kpcyl   start Claude Code with your login; it acts without asking (yolo)\n") {
		t.Errorf("kp help lacks kpcyl:\n%s", short)
	}
	all := run(t, []string{"help", "all"}, student, more, teacher, kc).out
	for _, want := range []string{"kp panel", "kp status", "More:", "kp journal", "kp doctor", "For teachers:", "kp course", "kp --version"} {
		if !strings.Contains(all, want) {
			t.Errorf("kp help all lacks %q:\n%s", want, all)
		}
	}
	sub := run(t, []string{"help", "journal"}, student, more, teacher, kc)
	if sub.code != 0 || !strings.Contains(sub.out, "what the apps wrote") {
		t.Errorf("kp help journal: %d %q", sub.code, sub.out)
	}
}

func TestUnknownCommand(t *testing.T) {
	r := run(t, []string{"statsu"})
	if r.code != 2 || r.err != "kp: \"statsu\" is not a kingo-pod command. See: kp help\n" {
		t.Errorf("code %d, err %q", r.code, r.err)
	}
	if strings.Contains(r.log, "statsu") {
		t.Errorf("log holds what was typed:\n%s", r.log)
	}
	r = run(t, []string{"help", "statsu"})
	if r.code != 2 || !strings.Contains(r.err, "kingo-pod has no command \"statsu\"") {
		t.Errorf("help statsu: code %d, err %q", r.code, r.err)
	}
	r = run(t, []string{"--nonsense"})
	if r.code != 2 || !strings.Contains(r.err, "See: kp help") {
		t.Errorf("--nonsense: code %d, err %q", r.code, r.err)
	}
}

func TestLogNamesTheCommand(t *testing.T) {
	r := run(t, []string{"help"})
	if !strings.Contains(r.log, "command=\"kp help\"") {
		t.Errorf("log:\n%s", r.log)
	}
}
