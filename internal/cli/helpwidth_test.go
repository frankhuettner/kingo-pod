package cli

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// Every line of the help fits a terminal of 80 columns: a line that wraps
// loses what it belongs to (Frank, 4 Dec 2026: "text verschiebt oft im
// terminal"). Each line also stands on its own, without "the same".
func TestHelpFitsEightyColumns(t *testing.T) {
	l := newLaptop(t)
	var paths [][]string
	var walk func(c *cobra.Command, path []string)
	walk = func(c *cobra.Command, path []string) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "completion" {
				continue
			}
			p := append(append([]string{}, path...), sub.Name())
			paths = append(paths, p)
			walk(sub, p)
		}
	}
	walk(l.newApp("", nil, nil, nil).root(), nil)
	pages := map[string]string{"kp help all": l.run("", "help", "all").out}
	for _, p := range paths {
		pages["kp "+strings.Join(p, " ")+" --help"] = l.run("", append(p, "--help")...).out
	}
	for name, page := range pages {
		for _, line := range strings.Split(page, "\n") {
			if n := utf8.RuneCountInString(line); n > 80 {
				t.Errorf("%s: %d columns: %s", name, n, line)
			}
			if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), strings.Fields(line + " x")[0])), "the same") {
				t.Errorf("%s: %q needs the line above it", name, line)
			}
		}
	}
}
