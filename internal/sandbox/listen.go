package sandbox

import (
	"slices"
	"strings"
)

// ListenFix is what the agent hears when a command would start a server on
// every network card (Frank, 2 Dec 2026: the agents' hook and plugin, "B").
const ListenFix = "kingo-pod: not run. This would start a server on every network card (0.0.0.0), where everyone in the same Wi-Fi reaches it. Start it on 127.0.0.1 instead, for example: python3 -m http.server --bind 127.0.0.1, vite --host 127.0.0.1, uvicorn --host 127.0.0.1."

// ListensEverywhere reports whether a shell command would start a server on
// every network card, as far as its words show it: python3 -m http.server
// without --bind (it binds to all interfaces by default, Python docs,
// http.server), vite's --host without an address, an address flag or a
// HOST variable set to 0.0.0.0, :: or [::] (Jupyter's --ip also to *), and
// an address 0.0.0.0:<port> (php -S, gunicorn -b). It cannot see what a
// script or a config file says (npm run dev with host in vite.config): the
// sandbox cannot limit listening to an address, so this catches the common
// cases only.
func ListensEverywhere(command string) bool {
	for _, words := range commands(command) {
		if len(words) == 0 || slices.Contains([]string{"echo", "printf", "grep", "egrep", "rg", "git"}, words[0]) {
			continue
		}
		if slices.Contains(words, "http.server") && !slices.ContainsFunc(words, func(w string) bool {
			return w == "--bind" || w == "-b" || strings.HasPrefix(w, "--bind=")
		}) {
			return true
		}
		for i, w := range words {
			name, value, set := strings.Cut(w, "=")
			if set && (slices.Contains(addressFlags, name) || name == "HOST" || name == "HOSTNAME") && (everywhere(value) || name == "--ip" && value == "*") {
				return true
			}
			if slices.Contains(addressFlags, w) {
				// Jupyter takes * for every address; ls -b * does not mean one
				if i+1 < len(words) && (everywhere(words[i+1]) || w == "--ip" && words[i+1] == "*") {
					return true
				}
				// vite: --host without an address listens on all of them
				if w == "--host" && (i+1 == len(words) || strings.HasPrefix(words[i+1], "-")) {
					return true
				}
			}
			if strings.HasPrefix(w, "0.0.0.0:") || strings.HasPrefix(w, "[::]:") {
				return true
			}
		}
	}
	return false
}

// addressFlags name the address a server listens on, in the usual tools.
var addressFlags = []string{"--host", "--hostname", "-H", "--bind", "-b", "--ip", "--address", "--addr", "--listen", "--server.address"}

func everywhere(v string) bool {
	return slices.Contains([]string{"0.0.0.0", "::", "[::]"}, v) || strings.HasPrefix(v, "0.0.0.0:") || strings.HasPrefix(v, "[::]:")
}

// commands splits a shell command line into its simple commands, and each
// into words, roughly as a shell does: quotes keep a word together, and ;
// & | ( ) and new lines end a command.
func commands(line string) [][]string {
	var out [][]string
	var words []string
	var word strings.Builder
	inWord := false
	var quote rune
	end := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			end()
		case strings.ContainsRune(";&|()\n", r):
			end()
			if len(words) > 0 {
				out = append(out, words)
				words = nil
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	end()
	if len(words) > 0 {
		out = append(out, words)
	}
	return out
}
