package keys_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// The real age-plugin-se on a Mac of the CI (kingo2.yml, job test, with
// KINGO_TEST_REAL_AGE_PLUGIN=1): kingo-pod downloads it as it does for a
// student, with the pinned sum and without the quarantine mark, and macOS
// runs it although it is only signed ad hoc. GitHub's Macs have a Secure
// Enclave (CI run 47539981027): there a key made with the access control
// none (no Touch ID) locks a file key and a key, and kingo-pod's own
// client of the plugin protocol opens them with the real plugin. A Mac
// without one must get kingo-pod's words for that. Touch ID itself only
// Frank's test on his Mac tries.
func TestRealAgePluginSE(t *testing.T) {
	if os.Getenv("KINGO_TEST_REAL_AGE_PLUGIN") == "" || runtime.GOOS != "darwin" {
		t.Skip("the real age-plugin-se: on a Mac of the CI only")
	}
	it, err := versions.Item("age-plugin-se", versions.Platform())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	path, err := fetch.Get(ctx, http.DefaultClient, it, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("download with the pinned sum: %v", err)
	}
	if out, _ := exec.Command("/usr/bin/xattr", path).CombinedOutput(); strings.Contains(string(out), "com.apple.quarantine") {
		t.Errorf("kingo-pod's download has the quarantine mark: %s", out)
	}
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "v"+it.Version {
		t.Fatalf("--version: %v %q (does macOS block a program signed ad hoc?)", err, out)
	}

	e := keys.SecureEnclave{Plugin: func(context.Context) (string, error) { return path, nil }, AccessControl: "none"}
	o := &keys.Opener{Enclave: e, Host: keys.ThisHost()}
	seal, err := o.Seal(ctx)
	if errors.Is(err, keys.ErrNoEnclave) {
		t.Logf("outcome: this Mac has no Secure Enclave, and kingo-pod says: %v", err)
		return
	}
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	const key = "sk-or-v1-0123456789abcdefghijklmnopqrstuvwxyz0123456789ghijklmnopqrstuv3f9a"
	f := &keys.File{Seal: seal}
	f.Put(keys.Key{Name: "ci", Kind: "openrouter", Value: key})
	file := filepath.Join(t.TempDir(), "keys.toml")
	if err := f.Save(file); err != nil {
		t.Fatal(err)
	}
	f, _ = keys.Load(file)
	if v, err := o.Value(ctx, f, f.Keys[0]); err != nil || v != key {
		t.Fatalf("open with the real plugin: %q %v", v, err)
	}
	t.Logf("outcome: this Mac has a Secure Enclave; the real age-plugin-se opened the file key through kingo-pod's client")
	// a key of the Secure Enclave this Mac does not have: the plugin's
	// error of the kind identity
	bad := *seal
	bad.Identity = strings.Replace(seal.Identity, seal.Identity[20:30], "qqqqqqqqqq", 1)
	if _, err := (&keys.Opener{Enclave: e}).Identity(ctx, &bad); err == nil {
		t.Error("a broken identity opened")
	} else {
		t.Logf("a broken identity: %v (not in this Secure Enclave: %t)", err, errors.Is(err, keys.ErrNotInEnclave))
	}
}
