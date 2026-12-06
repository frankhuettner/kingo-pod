package cli

import (
	"io"
	"strings"
	"testing"
)

// Enter takes the default: Yes where the student asked for the step just
// before (the course whose line they pasted, Podman for it), No elsewhere
// (part 7l).
func TestEnterTakesTheDefault(t *testing.T) {
	for _, c := range []struct {
		name string
		ask  func(a *App) (bool, error)
		want bool
	}{
		{"asked", func(a *App) (bool, error) { return a.confirmAsked("Install abp-fmba-2027?", "") }, true},
		{"safe", func(a *App) (bool, error) { return a.confirmWith("Remove your key?", "") }, false},
	} {
		a := &App{In: strings.NewReader("\r"), Out: io.Discard}
		got, err := c.ask(a)
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", c.name, got, err, c.want)
		}
	}
}
