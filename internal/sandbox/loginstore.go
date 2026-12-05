package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The names of the Claude login in the profile (Profile, Way Login) and in
// nono's store, where they mark the tokens of this login: nono lets a token
// be used by "oauth.<provider>" at the token endpoint and by
// "proxy.<route>" (with "_<n>" when the provider has more than one api_host)
// on the way to the model (nono 0.83: proxy_runtime.rs, as in 0.82).
const (
	ClaudeProvider = "claude_code"
	ClaudeRoute    = "claude_code_oauth"
)

// LoginStore is the file where nono keeps the real tokens of every login it
// captured, as plain text, readable by the owner only, for 90 days:
// $XDG_STATE_HOME/nono/oauth-capture/providers.json, else under
// ~/.local/state, on a Mac too (nono 0.83: state_paths.rs, proxy_runtime.rs).
// nono itself has no command to forget them. kingo starts nono with the
// student's XDG_STATE_HOME (agent.environment keeps it).
func LoginStore(getenv func(string) string, home string) string {
	base := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "nono", "oauth-capture", "providers.json")
}

// ForgetLogin deletes from nono's store at path every token that provider or
// route may use, and reports how many it deleted. The tokens of other logins
// stay as they are, also the fields kingo does not know. No file: nothing to
// do. A store of another format than nono 0.83's (version 1) is an error,
// and ForgetLogin changes nothing then.
//
// nono reads the file when a sandbox starts and writes all it holds when it
// captures a token: a sandbox with this login that runs now would write the
// tokens back. The caller makes sure none runs (the login lock).
func ForgetLogin(path, provider, route string) (int, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var store map[string]json.RawMessage
	if err := json.Unmarshal(data, &store); err != nil {
		return 0, fmt.Errorf("kingo-pod cannot read the sandbox's file of logins, %s: %w", path, err)
	}
	var version int
	if err := json.Unmarshal(store["version"], &version); err != nil || version != 1 {
		return 0, fmt.Errorf("the sandbox's file of logins, %s, has a format kingo-pod does not know (version %s)", path, store["version"])
	}
	var tokens map[string]json.RawMessage
	if raw, ok := store["tokens"]; ok {
		if err := json.Unmarshal(raw, &tokens); err != nil {
			return 0, fmt.Errorf("kingo-pod cannot read the sandbox's file of logins, %s: %w", path, err)
		}
	}
	gone := 0
	for stand, raw := range tokens {
		var t struct {
			Consumers []string `json:"admitted_consumers"`
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return 0, fmt.Errorf("kingo-pod cannot read the sandbox's file of logins, %s: %w", path, err)
		}
		for _, c := range t.Consumers {
			if usedBy(c, provider, route) {
				delete(tokens, stand)
				gone++
				break
			}
		}
	}
	if gone == 0 {
		return 0, nil
	}
	if store["tokens"], err = json.Marshal(tokens); err != nil {
		return 0, err
	}
	out, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return 0, err
	}
	// as nono writes it: whole, in one step, for the owner only
	if err := fsx.WriteFile(path, append(out, '\n'), 0o600, 0o700); err != nil {
		return 0, fmt.Errorf("kingo-pod could not write the sandbox's file of logins, %s: %w", path, err)
	}
	return gone, nil
}

// usedBy reports whether consumer, a name in nono's store, is provider's at
// the token endpoint or route's (route_<n>) on the way to the model.
func usedBy(consumer, provider, route string) bool {
	if consumer == "oauth."+provider || consumer == "proxy."+route {
		return true
	}
	n, ok := strings.CutPrefix(consumer, "proxy."+route+"_")
	if !ok || n == "" {
		return false
	}
	for _, r := range n {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
