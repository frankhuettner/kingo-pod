package course

import (
	"bytes"
	"os"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// State is what kingo found when it last asked a course's server for a new
// file (plan of step 3, "Update beim Start"). It lives in kingo's state
// folder: losing it costs one download.
type State struct {
	Checked time.Time `toml:"checked"`
	// Missed says why the last question got no answer: offline, or what
	// the server answered. "" when it got one.
	Missed string `toml:"missed,omitempty"`
	// The server's names for the file it gave last, for the next question:
	// an unchanged file then costs one short answer (304).
	ETag         string `toml:"etag,omitempty"`
	LastModified string `toml:"last-modified,omitempty"`
	// Waits is a version that waits for kingo update; nil if none.
	Waits *Waiting `toml:"waits,omitempty"`
	// Refused is the payload SHA-256 of a file kingo did not take: kingo
	// does not download it again.
	Refused string `toml:"refused,omitempty"`
}

// Waiting is a version that waits for kingo update: which, why, and its
// file's payload SHA-256.
type Waiting struct {
	Version string `toml:"version"`
	Why     string `toml:"why"`
	SHA256  string `toml:"sha256"`
}

// Said reports whether kingo told the student about the file with the
// payload sum already: it refused it, or it waits.
func (s State) Said(sum string) bool {
	return sum == s.Refused || s.Waits != nil && sum == s.Waits.SHA256
}

// LoadState reads the state; a missing or damaged one is none.
func LoadState(path string) State {
	var s State
	data, err := os.ReadFile(path)
	if err != nil || toml.NewDecoder(bytes.NewReader(data)).Decode(&s) != nil {
		return State{}
	}
	return s
}

// Save writes the state in one step.
func (s State) Save(path string) error {
	body, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte("# What kingo-pod found when it last asked the course's server. kingo-pod writes this file.\n\n"), body...), 0o600, 0o700)
}
