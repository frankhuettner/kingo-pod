package apps

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The lock of all apps: held once within a kingo, however deep; another
// kingo waits, also when it only stops the apps (code review of step 4:
// kc stopped another course's apps without it).
func TestHold(t *testing.T) {
	m := newManager(t, &fake{ps: "[]"})
	m.Lock = filepath.Join(t.TempDir(), "apps", "lock")
	outer, err := m.Hold()
	if err != nil {
		t.Fatal(err)
	}
	inner, err := m.Hold()
	if err != nil {
		t.Fatal(err)
	}
	inner()
	if _, err := fsx.TryLock(m.Lock); !errors.Is(err, fsx.ErrHeld) {
		t.Fatal("free while the outer still holds it:", err)
	}
	outer()
	outer() // once only
	free, err := fsx.TryLock(m.Lock)
	if err != nil {
		t.Fatal("still held:", err)
	}

	// another kingo holds it: StopAll waits
	done := make(chan error, 1)
	go func() { done <- m.StopAll(context.Background()) }()
	select {
	case <-done:
		t.Fatal("StopAll did not wait for the lock")
	case <-time.After(200 * time.Millisecond):
	}
	free()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("StopAll did not go on")
	}
}
