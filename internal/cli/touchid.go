package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// Touch ID for the keys (part 7d; Frank, 6 Dec 2026: "Jetzt, erst aus").
// kp setup turns it on, on a Mac with a Secure Enclave and macOS 14 or
// newer; off by default until Frank's test on a real Mac. Then keys.toml
// holds each key locked to a key in the Secure Enclave (keys.Seal), and
// kingo-pod opens a key only to use it: once at each start of an agent,
// for kp keys check, and for kp up when the key the apps hold must change.
// kp keys, kp status, kp projects and kp doctor never ask.

// enclave is a.Enclave, or this Mac's Secure Enclave.
func (a *App) enclave() keys.Enclave {
	if a.Enclave != nil {
		return a.Enclave
	}
	return keys.SecureEnclave{
		Plugin: a.agePlugin,
		Host:   func(context.Context) string { return thisHost() },
		Say:    func(s string) { fmt.Fprintln(a.Err, s) },
	}
}

// thisHost is this Mac's id (keys.HostID), asked once per kp.
var thisHost = sync.OnceValue(func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return keys.HostID(ctx)
})

// testPlugin names a stand-in for age-plugin-se (the CI, on Linux too);
// "" in real use.
const testPlugin = "KINGO_TEST_AGE_PLUGIN"

// agePlugin is the path of age-plugin-se: the fixed copy, downloaded the
// first time.
func (a *App) agePlugin(ctx context.Context) (string, error) {
	if p := a.Getenv(testPlugin); p != "" {
		return p, nil
	}
	return a.program(ctx, "age-plugin-se")
}

// enclaveHere reports whether Touch ID can guard the keys here: a Mac with
// macOS 14 or newer. Whether it has a Secure Enclave, only age-plugin-se
// finds out, when it makes the key.
func (a *App) enclaveHere() bool {
	return a.Getenv(testPlugin) != "" || a.GOOS == "darwin" && keys.EnclaveOS()
}

// testSeconds is a number of seconds a test sets in name; 0 without.
func testSeconds(getenv func(string) string, name string) int {
	n, err := strconv.Atoi(getenv(name))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// dropForeign takes out the keys that Touch ID locked on another Mac: this
// Mac cannot open them, and a key added now must not be locked to that
// Mac either. Their names go into the message, so the student knows what
// to paste again.
func (a *App) dropForeign(f *keys.File) bool {
	if f.Seal == nil || f.Seal.Host == "" {
		return false
	}
	if here := thisHost(); here == "" || here == f.Seal.Host {
		return false
	}
	var gone []string
	kept := f.Keys[:0]
	for _, k := range f.Keys {
		if k.IsSealed() {
			gone = append(gone, fmt.Sprintf("%q", k.Name))
		} else {
			kept = append(kept, k)
		}
	}
	f.Keys, f.Seal = kept, nil
	if err := f.Save(a.Places.KeysFile()); err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not save your keys: %v\n", err)
		return true
	}
	fmt.Fprintf(a.Err, "! %v. kingo-pod took them out of your keys: %s. Paste them again: kp keys add <name>\n  To guard your keys with Touch ID on this Mac, run: kp setup\n",
		keys.ErrOtherMac, andList(gone))
	return true
}

// touchID turns Touch ID for the keys on or off. On: one key in the
// Secure Enclave, and every key locked to it, in one step (the file is
// swapped whole). Off: each key opened once, and kept as before.
func (a *App) touchID(ctx context.Context, on bool) error {
	f, _, err := a.loadKeys()
	if err != nil {
		return err
	}
	a.dropForeign(f)
	path := a.Places.KeysFile()
	switch {
	case on && f.Seal != nil:
		fmt.Fprintln(a.Out, "✓ Touch ID guards your keys already.")
		return nil
	case on && !a.enclaveHere():
		return errors.New("Touch ID can guard your keys on a Mac with macOS 14 or newer. Nothing changed")
	case on:
		fmt.Fprintln(a.Err, "kingo-pod makes a key in this Mac's Secure Enclave …")
		seal, err := a.enclave().Make(ctx)
		if err != nil {
			return fmt.Errorf("%w. Nothing changed", err)
		}
		f.Seal = &seal
		if err := f.Save(path); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "✓ Touch ID guards your keys now. kingo-pod asks for your finger, or your Mac's password, once at each start of an agent.")
		fmt.Fprintln(a.Out, "  A copy of your keys file is useless on another Mac. Backups from before, such as Time Machine, may still hold your keys readable.")
		return nil
	case f.Seal == nil:
		fmt.Fprintln(a.Out, "Touch ID does not guard your keys. Nothing changed.")
		return nil
	}
	n := 0
	for _, k := range f.Keys {
		if k.IsSealed() {
			n++
		}
	}
	if n > 1 {
		fmt.Fprintf(a.Err, "Touch ID asks %d times, once for each of your keys.\n", n)
	}
	var kept []keys.Key
	var gone []string
	for _, k := range f.Keys {
		if !k.IsSealed() {
			kept = append(kept, k)
			continue
		}
		v, err := a.keyValue(ctx, f, k)
		switch {
		case errors.Is(err, keys.ErrCannotOpen):
			// an erased Mac: the key in its Secure Enclave is gone
			gone = append(gone, fmt.Sprintf("%q", k.Name))
			continue
		case err != nil:
			return fmt.Errorf("%w. Nothing changed", err)
		}
		kept = append(kept, keys.Key{Name: k.Name, Kind: k.Kind, Value: v, Added: k.Added})
	}
	f.Keys, f.Seal = kept, nil
	if err := f.Save(path); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "✓ Touch ID no longer guards your keys. Your keys file holds them readable by you alone, as before.")
	if len(gone) > 0 {
		fmt.Fprintf(a.Out, "! Touch ID could not open %s, so kingo-pod took them out. Paste them again: kp keys add <name>\n", andList(gone))
	}
	return nil
}

// touchIDFlag reads kp setup --touch-id: "on", "off", or "" (keep).
func touchIDFlag(v string) (on, set bool, err error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return false, false, nil
	case "on":
		return true, true, nil
	case "off":
		return false, true, nil
	}
	return false, false, usageError{fmt.Sprintf("--touch-id takes on or off, not %q", v)}
}
