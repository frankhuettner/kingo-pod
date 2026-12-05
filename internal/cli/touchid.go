package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// Touch ID for the keys (part 7d; internal/keys/seal.go): kp setup turns
// it on, on a Mac with a Secure Enclave and macOS 14 or newer, off by
// default until Frank's test on a real Mac. kingo-pod then opens the keys
// with one Touch ID per kp, and only to use a key: at each start of an
// agent, for kp keys check, and for kp up when an app must get a key
// anew. kp keys, kp status, kp projects and kp doctor never ask.
// kingo-pod deletes no key: what it cannot open, it sets aside (SetAside).

// enclave is a.Enclave, or this Mac's Secure Enclave.
func (a *App) enclave() keys.Enclave {
	if a.Enclave != nil {
		return a.Enclave
	}
	return keys.SecureEnclave{Plugin: a.agePlugin, Say: func(s string) { fmt.Fprintln(a.Err, s) }}
}

// opener opens the keys, with one Touch ID per kp.
func (a *App) opener() *keys.Opener {
	a.openerOnce.Do(func() { a.keyOpener = &keys.Opener{Enclave: a.enclave(), Host: keys.ThisHost} })
	return a.keyOpener
}

// keyValue is the key itself: as keys.toml holds it, or opened.
func (a *App) keyValue(ctx context.Context, f *keys.File, k keys.Key) (string, error) {
	v, err := a.opener().Value(ctx, f, k)
	return v, keysHint(err)
}

// keysHint adds the way out to keys of another Mac.
func keysHint(err error) error {
	if errors.Is(err, keys.ErrOtherMac) && !strings.Contains(err.Error(), startOver) {
		return fmt.Errorf("%w. %s", err, startOver)
	}
	return err
}

// holdAgents holds the agents' lock, shared, for an agent's session.
// While kp setup --touch-id changes the keys, it says so and waits.
func (a *App) holdAgents() (unlock func(), err error) {
	unlock, err = fsx.TryLockShared(a.agentsLock())
	if !errors.Is(err, fsx.ErrHeld) {
		return unlock, err
	}
	fmt.Fprintln(a.Err, "kp setup changes how your keys are kept now. The agent starts when it is done …")
	return fsx.LockShared(a.agentsLock())
}

// startOver is the way out of keys that cannot be opened.
const startOver = "To set them aside and paste them again, run in a terminal: kp setup --touch-id off"

// foreignSeal is an error when Touch ID locked f's keys on another Mac:
// nothing may be saved to that seal, and kingo-pod deletes no key.
func foreignSeal(f *keys.File) error {
	if f.Seal.Foreign(keys.ThisHost) {
		return fmt.Errorf("%w. Nothing changed. %s", keys.ErrOtherMac, startOver)
	}
	return nil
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

// agentsLock is held, shared, by every agent's session, and alone by
// touchID: Touch ID does not turn on or off under a running agent, whose
// way to its key (keys.Session, or none) was set at its start.
func (a *App) agentsLock() string { return filepath.Join(a.Places.State, "agents.lock") }

// keySockets is the folder of the sessions' sockets: in kp's state
// folder, which the sandbox cannot write.
func (a *App) keySockets() string {
	if a.KeySockets != "" {
		return a.KeySockets
	}
	return filepath.Join(a.Places.State, "run")
}

// askSetAside asks, in a terminal only, whether to set aside the keys
// kingo-pod cannot open (why). Tests answer for the student.
var askSetAside = func(a *App, why error) (bool, error) {
	if !a.interactive() {
		return false, fmt.Errorf("%w. Nothing changed. In a terminal, kp setup --touch-id off offers to set your locked keys aside, so that you can paste them again", why)
	}
	fmt.Fprintf(a.Err, "! %v.\n", why)
	return a.confirmWith("Set your locked keys aside, so that you can paste them again?",
		"kingo-pod deletes no key: it keeps the whole keys file beside it, as keys.toml.locked-<date>, and keeps your keys that are not locked.")
}

// touchID turns Touch ID for the keys on ("on") or off ("off"). On: a
// key in the Secure Enclave, a file key locked to it, and every key
// locked to that, in one step (the file is swapped whole); no Touch ID.
// Off: one Touch ID opens every key, kept as it was. Keys that cannot be
// opened (another Mac, an erased one, whatever age-plugin-se says) are set
// aside after a yes in a terminal, never deleted.
func (a *App) touchID(ctx context.Context, want string) error {
	// what changes nothing, before the lock: it waits for no agent
	f, _, err := a.loadKeys()
	if err != nil {
		return err
	}
	switch foreign := f.Seal.Foreign(keys.ThisHost); {
	case want == "on" && f.Seal != nil && !foreign:
		fmt.Fprintln(a.Out, "✓ Touch ID guards your keys already.")
		fmt.Fprintln(a.Out, "  If kingo-pod cannot open them any more, start over: kp setup --touch-id off, then kp setup --touch-id on.")
		return nil
	case want == "on" && !a.enclaveHere():
		return errors.New("Touch ID can guard your keys on a Mac with macOS 14 or newer. Nothing changed")
	case want == "off" && f.Seal == nil:
		fmt.Fprintln(a.Out, "Touch ID does not guard your keys. Nothing changed.")
		return nil
	}
	unlock, err := fsx.TryLock(a.agentsLock())
	if errors.Is(err, fsx.ErrHeld) {
		return errors.New("an agent runs now, and its way to your key was set at its start. Close your agents first, then run kp setup again")
	}
	if err != nil {
		return err
	}
	defer unlock()
	if f, _, err = a.loadKeys(); err != nil { // as it is under the lock
		return err
	}
	path := a.Places.KeysFile()
	var seal *keys.Seal
	if want == "on" {
		// the key in the Secure Enclave first: if that fails, nothing changed
		fmt.Fprintln(a.Err, "kingo-pod makes a key in this Mac's Secure Enclave …")
		if seal, err = a.opener().Seal(ctx); err != nil {
			return fmt.Errorf("%w. Nothing changed", err)
		}
	}
	if f.Seal != nil { // off; or on, with keys of another Mac
		var why error = keys.ErrOtherMac
		if !f.Seal.Foreign(keys.ThisHost) {
			why = f.Unseal(func(k keys.Key) (string, error) { return a.keyValue(ctx, f, k) })
		}
		switch {
		case why == nil:
			if err := f.Save(path); err != nil {
				return err
			}
		case ctx.Err() != nil:
			return why
		default:
			yes, err := askSetAside(a, why)
			if err != nil {
				return err
			}
			if !yes {
				fmt.Fprintln(a.Out, "Nothing changed.")
				return nil
			}
			names, aside, err := keys.SetAside(path, a.Now())
			if err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "✓ kingo-pod set aside %s, in %s. Paste them again: kp keys add <name>\n", quotedList(names), a.short(aside))
		}
		if want == "off" {
			fmt.Fprintln(a.Out, "✓ Touch ID no longer guards your keys. Your keys file holds them readable by you alone, as before.")
			return nil
		}
		if f, _, err = a.loadKeys(); err != nil {
			return fmt.Errorf("Touch ID is not on: %w", err)
		}
	}
	f.Seal = seal
	if err := f.Save(path); err != nil {
		return fmt.Errorf("Touch ID is not on: %w", err)
	}
	fmt.Fprintln(a.Out, "✓ Touch ID guards your keys now. kingo-pod asks for your finger, or your Mac's password, once at each start of an agent.")
	fmt.Fprintln(a.Out, "  A copy of your keys file is useless on another Mac. Backups from before, such as Time Machine, may still hold your keys readable.")
	return nil
}

// touchIDValue reads kp setup --touch-id: "on", "off", or "" (keep).
func touchIDValue(v string) (string, error) {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "", "on", "off":
		return v, nil
	}
	return "", usageError{fmt.Sprintf("--touch-id takes on or off, not %q", v)}
}
