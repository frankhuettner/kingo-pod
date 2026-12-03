package apps

import (
	"sync"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// held is the lock of all apps, as this kingo holds it (plan of step 4,
// part 4a: one lock for up and down): one kingo at a time changes the
// apps. Each method that changes them takes it itself, so that no caller
// forgets it (code review of step 4); within one kingo it is taken once,
// however deep the calls go.
var held struct {
	sync.Mutex
	n       int
	release func()
}

// Hold takes the lock of all apps, the file m.Lock, unless this kingo
// holds it already; release lets it go. Without m.Lock (tests) it takes
// nothing.
func (m *Manager) Hold() (release func(), err error) {
	if m.Lock == "" {
		return func() {}, nil
	}
	held.Lock()
	defer held.Unlock()
	if held.n == 0 {
		if held.release, err = fsx.Lock(m.Lock); err != nil {
			return nil, err
		}
	}
	held.n++
	var once sync.Once
	return func() {
		once.Do(func() {
			held.Lock()
			defer held.Unlock()
			if held.n--; held.n == 0 {
				held.release()
				held.release = nil
			}
		})
	}, nil
}
