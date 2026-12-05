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
// runs it although it is only signed ad hoc. Then keygen: GitHub's Macs
// are virtual and very likely have no Secure Enclave, so kingo-pod must
// say so in its words; if one has, the key must be one kingo-pod can use.
// The test says which of the two it saw. It never opens a key: that needs
// Touch ID, which only Frank's test on his Mac tries.
func TestRealAgePluginSE(t *testing.T) {
	if os.Getenv("KINGO_TEST_REAL_AGE_PLUGIN") == "" || runtime.GOOS != "darwin" {
		t.Skip("the real age-plugin-se: on a Mac of the CI only")
	}
	it, err := versions.Item("age-plugin-se", versions.Platform())
	if err != nil {
		t.Fatal(err)
	}
	share, cache := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	path, err := fetch.Get(ctx, http.DefaultClient, it, share, cache)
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
	t.Logf("age-plugin-se --version: %s", strings.TrimSpace(string(out)))

	e := keys.SecureEnclave{
		Plugin: func(context.Context) (string, error) { return path, nil },
		Host:   keys.HostID,
	}
	seal, err := e.Make(ctx)
	switch {
	case errors.Is(err, keys.ErrNoEnclave):
		t.Logf("outcome: this Mac has no Secure Enclave, and kingo-pod says: %v", err)
	case err != nil:
		t.Fatalf("keygen: %v", err)
	default:
		t.Logf("outcome: this Mac has a Secure Enclave; the recipient %s…, made on %s", seal.Recipient[:16], seal.Host)
		f := &keys.File{Seal: &seal}
		f.Put(keys.Key{Name: "ci", Kind: "openrouter", Value: "sk-or-v1-0123456789abcdef0123456789abcdef3f9a"})
		if err := f.Save(filepath.Join(t.TempDir(), "keys.toml")); err != nil || !f.Keys[0].IsSealed() {
			t.Errorf("locking to the Secure Enclave's recipient: %v %+v", err, f.Keys[0])
		}
	}
}
