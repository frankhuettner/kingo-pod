package keys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestID(t *testing.T) {
	for in, want := range map[string]string{"course key": "course-key", "  My  Own ": "my-own", "k1": "k1"} {
		if got := ID(in); got != want {
			t.Errorf("ID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"course key", "my-own", "Key 2", "키"} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "---", "a/b", "sk-or-v1-0123456789abcdef0123456789", "x;rm"} {
		if err := CheckName(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestSaveLoadPutRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kingo")
	path := filepath.Join(dir, "keys.toml")
	f, err := Load(path)
	if err != nil || len(f.Keys) != 0 {
		t.Fatalf("missing file: %v %v", f, err)
	}
	added := time.Date(2027, 3, 2, 10, 0, 0, 0, time.UTC)
	if err := f.Put(Key{Name: "course key", Kind: "openrouter", Value: " sk-or-v1-aaaa \n", Added: added}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(Key{Name: "my own", Kind: "openrouter", Value: "sk-or-v1-bbbb", Added: added}); err != nil {
		t.Fatal(err)
	}
	if err := f.Put(Key{Name: "Course Key", Kind: "openrouter", Value: "sk-or-v1-cccc", Added: added}); err != nil {
		t.Fatal(err)
	}
	if len(f.Keys) != 2 {
		t.Fatalf("replace by id did not replace: %+v", f.Keys)
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, dir: 0o700} {
		fi, _ := os.Stat(p)
		if fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
	g, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	k, ok := g.Find("course-key")
	if !ok || k.Value != "sk-or-v1-cccc" || k.Name != "Course Key" || !k.Added.Equal(added) {
		t.Errorf("Find: %+v %v", k, ok)
	}
	if !g.Remove("my own") || g.Remove("my own") || len(g.Keys) != 1 {
		t.Errorf("Remove: %+v", g.Keys)
	}
}

func TestPutRejects(t *testing.T) {
	f := &File{}
	if err := f.Put(Key{Name: "x", Kind: "anthropic", Value: "v"}); err == nil {
		t.Error("unknown kind accepted")
	}
	if err := f.Put(Key{Name: "x", Kind: "openrouter", Value: "  "}); err == nil {
		t.Error("empty key accepted")
	}
}

func TestLoadMakesFilePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.toml")
	os.WriteFile(path, []byte("[[key]]\nname = \"a\"\nkind = \"openrouter\"\nvalue = \"v\"\nadded = 2027-03-02T10:00:00Z\n"), 0o644)
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"sk-or-v1-0123456789abcdef3f9a": "sk-or-v1-…3f9a",
		"short":                         "…",
	} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Mask("abcdefghijklmnopqrstuvwxyz"); strings.Contains(got, "klmnop") {
		t.Errorf("Mask shows too much: %q", got)
	}
}

func TestCheckOpenRouter(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch gotAuth {
		case "Bearer budget":
			fmt.Fprint(w, `{"data":{"limit":null,"limit_remaining":null,"usage":3,"effective_budget":{"limit_usd":10,"remaining_usd":7.4,"reset_interval":"weekly","spend_usd":2.6}}}`)
		case "Bearer limit":
			fmt.Fprint(w, `{"data":{"limit":100,"limit_remaining":74.5,"limit_reset":"monthly","usage":25.5,"effective_budget":null}}`)
		case "Bearer free":
			fmt.Fprint(w, `{"data":{"limit":null,"limit_remaining":null,"usage":1.25}}`)
		case "Bearer broken":
			fmt.Fprint(w, `not json`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	c, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "budget")
	if err != nil || c.String() != "$7.40 of $10 left this week" || c.Low() {
		t.Errorf("budget: %q %v", c, err)
	}
	if gotAuth != "Bearer budget" {
		t.Errorf("header %q", gotAuth)
	}
	c, err = CheckOpenRouter(ctx, srv.Client(), srv.URL, "limit")
	if err != nil || c.String() != "$74.50 of $100 left this month" {
		t.Errorf("limit: %q %v", c, err)
	}
	c, err = CheckOpenRouter(ctx, srv.Client(), srv.URL, "free")
	if err != nil || c.String() != "no limit set, $1.25 used" {
		t.Errorf("free: %q %v", c, err)
	}
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "wrong"); !errors.Is(err, ErrRejected) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "broken"); err == nil {
		t.Error("broken answer: no error")
	}
	srv.Close()
	if _, err := CheckOpenRouter(ctx, srv.Client(), srv.URL, "budget"); !errors.Is(err, ErrOffline) {
		t.Errorf("closed server: %v", err)
	}
}

func TestCreditLow(t *testing.T) {
	if !(Credit{Known: true, Limit: 10, Remaining: 1.5}).Low() {
		t.Error("1.50 of 10 is low")
	}
	if (Credit{Known: true, Limit: 10, Remaining: 2.5}).Low() {
		t.Error("2.50 of 10 is not low")
	}
	if (Credit{Known: true}).Low() || (Credit{}).Low() {
		t.Error("no limit or unknown is not low")
	}
}

func TestChecksRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "checks.toml")
	at := time.Date(2027, 3, 2, 11, 40, 0, 0, time.UTC)
	in := Checks{"course-key": {Checked: at, Credit: Credit{Known: true, Limit: 10, Remaining: 7.4, Reset: "weekly"}}}
	if err := in.Save(path); err != nil {
		t.Fatal(err)
	}
	out := LoadChecks(path)
	got := out["course-key"]
	if !got.Checked.Equal(at) || got.Credit != in["course-key"].Credit {
		t.Errorf("got %+v", got)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "sk-") {
		t.Errorf("checks hold a key:\n%s", data)
	}
	if len(LoadChecks(filepath.Join(t.TempDir(), "none.toml"))) != 0 {
		t.Error("missing file gives checks")
	}
}
