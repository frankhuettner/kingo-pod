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
		DiskEncrypted: func(context.Context) (bool, bool) { return true, true }}
	code := a.Run(args, extra...)
	closeLog()
	data, _ := os.ReadFile(p.LogFile())
	return result{code, out.String(), errb.String(), string(data)}
}

func TestVersion(t *testing.T) {
	r := run(t, []string{"--version"})
	if r.code != 0 || r.out != "kingo dev\n" {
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
		t.Errorf("bare kingo and kingo help differ:\n%s\n---\n%s", bare.out, help.out)
	}
	for _, want := range []string{"kingo dev · ", "kingo help", "More: kingo help all"} {
		if !strings.Contains(help.out, want) {
			t.Errorf("help lacks %q:\n%s", want, help.out)
		}
	}
	if strings.Contains(help.out, "completion") {
		t.Errorf("help shows cobra's completion command:\n%s", help.out)
	}
	if !strings.Contains(help.out, "kc · ko") || strings.Contains(help.out, "kingo kcy") || strings.Contains(help.out, "sandbox-exec") {
		t.Errorf("help shows the shortcuts wrongly:\n%s", help.out)
	}
}

func TestHelpLevels(t *testing.T) {
	student := &cobra.Command{Use: "panel", Short: "what runs and where", Annotations: map[string]string{levelKey: Student}, Run: func(*cobra.Command, []string) {}}
	more := &cobra.Command{Use: "journal", Short: "what the apps wrote", Run: func(*cobra.Command, []string) {}}
	teacher := &cobra.Command{Use: "course", Short: "make a course", Annotations: map[string]string{levelKey: Teacher}, Run: func(*cobra.Command, []string) {}}
	kc := &cobra.Command{Use: "kc", Hidden: true, Run: func(*cobra.Command, []string) {}}

	short := run(t, []string{"help"}, student, more, teacher, kc).out
	if !strings.Contains(short, "kingo panel") || strings.Contains(short, "kingo journal") || strings.Contains(short, "kingo doctor") || strings.Contains(short, "kingo course") {
		t.Errorf("kingo help:\n%s", short)
	}
	if !strings.Contains(short, "kc · ko") {
		t.Errorf("kingo help lacks kc · ko:\n%s", short)
	}
	all := run(t, []string{"help", "all"}, student, more, teacher, kc).out
	for _, want := range []string{"kingo panel", "kingo status", "More:", "kingo journal", "kingo doctor", "For teachers:", "kingo course", "kingo --version"} {
		if !strings.Contains(all, want) {
			t.Errorf("kingo help all lacks %q:\n%s", want, all)
		}
	}
	sub := run(t, []string{"help", "journal"}, student, more, teacher, kc)
	if sub.code != 0 || !strings.Contains(sub.out, "what the apps wrote") {
		t.Errorf("kingo help journal: %d %q", sub.code, sub.out)
	}
}

func TestUnknownCommand(t *testing.T) {
	r := run(t, []string{"statsu"})
	if r.code != 2 || r.err != "kingo: \"statsu\" is not a kingo command. See: kingo help\n" {
		t.Errorf("code %d, err %q", r.code, r.err)
	}
	if strings.Contains(r.log, "statsu") {
		t.Errorf("log holds what was typed:\n%s", r.log)
	}
	r = run(t, []string{"help", "statsu"})
	if r.code != 2 || !strings.Contains(r.err, "kingo has no command \"statsu\"") {
		t.Errorf("help statsu: code %d, err %q", r.code, r.err)
	}
	r = run(t, []string{"--nonsense"})
	if r.code != 2 || !strings.Contains(r.err, "See: kingo help") {
		t.Errorf("--nonsense: code %d, err %q", r.code, r.err)
	}
}

func TestLogNamesTheCommand(t *testing.T) {
	r := run(t, []string{"help"})
	if !strings.Contains(r.log, "command=\"kingo help\"") {
		t.Errorf("log:\n%s", r.log)
	}
}
