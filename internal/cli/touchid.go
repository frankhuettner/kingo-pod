package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// Touch ID for the keys (part 7d; internal/keys/seal.go): kp setup turns
// it on, on a Mac with a Secure Enclave and macOS 14 or newer, off by
// default until Frank's test on a real Mac. kingo-pod then opens the keys
// with one Touch ID per kp, and only to use a key: at each start of an
// agent, for kp keys check, and for kp up when an app must get a key
// anew. kp keys, kp status, kp projects and kp doctor never ask.

// enclave is a.Enclave, or this Mac's Secure Enclave.
func (a *App) enclave() keys.Enclave {
	if a.Enclave != nil {
		return a.Enclave
	}
	return keys.SecureEnclave{Plugin: a.agePlugin, Say: func(s string) { fmt.Fprintln(a.Err, s) }}
}

// opener opens the keys, with one Touch ID per kp.
func (a *App) opener() *keys.Opener {
	a.openerOnce.Do(func() { a.keyOpener = &keys.Opener{Enclave: a.enclave(), Host: keys.ThisHost()} })
	return a.keyOpener
}

// keyValue is the key itself: as keys.toml holds it, or opened.
func (a *App) keyValue(ctx context.Context, f *keys.File, k keys.Key) (string, error) {
	v, err := a.opener().Value(ctx, f, k)
	if errors.Is(err, keys.ErrOtherMac) {
		return "", fmt.Errorf("%w. Paste your key again: kp keys add %q", err, k.Name)
	}
	return v, err
}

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
// macOS 14 or newer (whether it has a Secure Enclave, only age-plugin-se
// finds out), or a test's stand-in.
func (a *App) enclaveHere() bool {
	return a.Enclave != nil || a.Getenv(testPlugin) != "" || a.GOOS == "darwin" && keys.EnclaveOS()
}

// dropForeign takes out the keys that Touch ID locked on another Mac, and
// says which: this Mac cannot open them, and a key saved now must not be
// locked to that Mac either. Every path that saves keys calls it first;
// keys.File.Save refuses such a seal anyway.
func (a *App) dropForeign(f *keys.File) []string {
	gone := f.DropForeign(keys.ThisHost())
	if len(gone) > 0 {
		fmt.Fprintf(a.Err, "! %v. kingo-pod takes them out of your keys: %s. Paste them again: kp keys add <name>\n  To guard your keys with Touch ID on this Mac, run: kp setup\n",
			keys.ErrOtherMac, quotedList(gone))
	}
	return gone
}

// touchID turns Touch ID for the keys on ("on") or off ("off"). On: a
// key in the Secure Enclave, a file key locked to it, and every key
// locked to that, in one step (the file is swapped whole); no Touch ID.
// Off: one Touch ID opens every key, kept as it was.
func (a *App) touchID(ctx context.Context, want string) error {
	f, _, err := a.loadKeys()
	if err != nil {
		return err
	}
	path := a.Places.KeysFile()
	gone := a.dropForeign(f)
	if len(gone) > 0 {
		if err := f.Save(path); err != nil {
			return err
		}
	}
	switch {
	case want == "on" && f.Seal != nil:
		fmt.Fprintln(a.Out, "✓ Touch ID guards your keys already.")
		return nil
	case want == "on" && !a.enclaveHere():
		return errors.New("Touch ID can guard your keys on a Mac with macOS 14 or newer. Nothing changed")
	case want == "on":
		fmt.Fprintln(a.Err, "kingo-pod makes a key in this Mac's Secure Enclave …")
		seal, err := a.opener().Seal(ctx)
		if err != nil {
			return fmt.Errorf("%w. Nothing changed", err)
		}
		f.Seal = seal
		if err := f.Save(path); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "✓ Touch ID guards your keys now. kingo-pod asks for your finger, or your Mac's password, once at each start of an agent.")
		fmt.Fprintln(a.Out, "  A copy of your keys file is useless on another Mac. Backups from before, such as Time Machine, may still hold your keys readable.")
		return nil
	case f.Seal == nil && len(gone) > 0:
		return nil // dropForeign said what happened
	case f.Seal == nil:
		fmt.Fprintln(a.Out, "Touch ID does not guard your keys. Nothing changed.")
		return nil
	}
	err = f.Unseal(func(k keys.Key) (string, error) { return a.keyValue(ctx, f, k) })
	switch {
	case errors.Is(err, keys.ErrNotInEnclave):
		// age-plugin-se said so itself; nothing else drops a key
		gone := f.DropSealed()
		if err := f.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "! %v. kingo-pod took out %s. Paste them again: kp keys add <name>\n", err, quotedList(gone))
	case err != nil:
		return fmt.Errorf("%w. Nothing changed", err)
	default:
		if err := f.Save(path); err != nil {
			return err
		}
	}
	fmt.Fprintln(a.Out, "✓ Touch ID no longer guards your keys. Your keys file holds them readable by you alone, as before.")
	return nil
}
