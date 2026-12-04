package keys

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Check is what kingo found when it last asked the provider about a key.
type Check struct {
	Checked  time.Time `toml:"checked"`
	Rejected bool      `toml:"rejected"`
	Credit   Credit    `toml:"credit"`
}

// Checks are the last checks by key id, kept in
// ~/.local/state/kingo/checks.toml. They hold no key.
type Checks map[string]Check

// LoadChecks reads the last checks. A missing or broken file means none:
// the next check writes it again.
func LoadChecks(path string) Checks {
	c := Checks{}
	data, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).Decode(&c); err != nil {
		return Checks{}
	}
	return c
}

// Save writes the checks in one step.
func (c Checks) Save(path string) error {
	body, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte("# What kingo-pod found when it last checked your keys. No keys here.\n\n"), body...), 0o600, 0o700)
}

// Credit is what a key may still spend, in US dollars.
type Credit struct {
	Known     bool    `toml:"known"`
	Limit     float64 `toml:"limit"`     // 0 with Known: no limit set
	Remaining float64 `toml:"remaining"` // valid when Limit > 0
	Reset     string  `toml:"reset"`     // "daily", "weekly", "monthly" or ""
	Usage     float64 `toml:"usage"`
}

// String says a known credit in the students' words, as a phrase that
// goes after "has" in a sentence: "Your key "course key" has $4.20 of $5
// left this week." A low credit always has a limit, so it reads after
// "has only" too. Callers say an unknown credit in their own words.
func (c Credit) String() string {
	switch {
	case !c.Known:
		return "credit unknown"
	case c.Limit <= 0:
		return fmt.Sprintf("used $%.2f and has no spending limit", c.Usage)
	}
	s := fmt.Sprintf("$%.2f of $%s left", c.Remaining, money(c.Limit))
	switch c.Reset {
	case "daily":
		s += " today"
	case "weekly":
		s += " this week"
	case "monthly":
		s += " this month"
	}
	return s
}

func money(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.2f", v)
}

// Low reports whether the credit is nearly used up: under a fifth of the
// limit or under one dollar. *(The threshold is decided at the build; this
// is the first proposal.)*
func (c Credit) Low() bool {
	return c.Known && c.Limit > 0 && (c.Remaining < c.Limit/5 || c.Remaining < 1)
}
