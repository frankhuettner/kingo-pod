// Package sandbox writes kingo's nono profiles and builds the nono command
// line. The profiles follow kingo 1.4 (setup/claude/nono-profile-*.json,
// written for nono 0.81), now as data in Go instead of text with sed.
package sandbox

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Way is how the agent reaches its model.
type Way int

const (
	// OpenRouter: the student's key, injected by nono's proxy.
	OpenRouter Way = iota
	// Login: the student's subscription (Claude Code only), kept by nono
	// outside the sandbox ("OAuth capture").
	Login
)

// Spec says what one profile allows.
type Spec struct {
	Name       string // the profile's name, e.g. "kingo-claude-course-key"
	Agent      string // "claude" or "opencode"
	Way        Way
	ConfigDir  string   // the agent's own folder (CLAUDE_CONFIG_DIR …), read and write
	Writable   []string // more folders the agent writes (its caches, locks)
	Readable   []string // folders the agent only reads (its fixed copy)
	Deny       []string // paths the agent may not touch, though a group opens them (macOS only)
	Vars       []string // environment variables that reach the agent
	Upstream   string   // the model's address behind nono's proxy
	UpstreamCA string   // a test's CA for Upstream (nono's tls_ca), "" for the system's
	KeyCommand []string // the command nono runs outside the sandbox to get the key; OpenRouter only
	KeyCache   int      // how long nono keeps that key, in seconds; 0: 900
	// MachRegister: the beginnings of names of Mach services the agent's
	// programs may register (macOS only; Chrome for look and clickthrough).
	MachRegister []string
	// Ports on this laptop the agent may connect to: the student's dev
	// server, the course's apps.
	Ports []int
	// OpenLaptop opens every port on this laptop, to connect and to
	// listen: the agent started without questions (kcy, kcyl, koy; Frank,
	// 2 Dec 2026).
	OpenLaptop bool
}

// keyCapture is the name of the command that gives nono the key
// (credential_key "cmd://kingo_key"; nono 0.65 and newer). nono runs it
// outside the sandbox, without a shell, and keeps the answer in memory for
// cache_ttl_secs; after that the next request runs it again (nono's
// docs, "CLI Command Capture"; proxy_runtime.rs).
const keyCapture = "kingo_key"

// Vars that reach every agent; nono drops all others (other API keys, .env).
// SHLVL: without it, the agent's bash takes itself for a login shell, reads
// /etc/bash.bashrc and ~/.bashrc, which the sandbox refuses, and every
// command result starts with "Permission denied" (kingo 1.4).
var baseVars = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "SHLVL",
	"TERM", "TERM_PROGRAM", "COLORTERM", "LANG", "LC_*", "TZ",
	"XDG_RUNTIME_DIR", "TMPDIR", "GIT_CONFIG_NOSYSTEM",
}

// Profile returns the profile as nono reads it.
func Profile(s Spec) map[string]any {
	allow := append([]string{s.ConfigDir, s.ConfigDir + ".lock"}, s.Writable...)
	p := map[string]any{
		"extends": "default",
		"meta": map[string]any{
			"name":        s.Name,
			"version":     "2.0.0",
			"description": "kingo-pod 2.0: " + s.Agent + " writes only to its project and its own folder",
		},
		"security": map[string]any{
			// WSL2 (Landlock V3) cannot force the traffic through nono's
			// proxy; without this nono refuses to start. On that kernel the
			// network is not locked. No effect on a Mac (kingo 1.4).
			"wsl2_proxy_policy": "insecure_proxy",
		},
		// Not the group claude_cache_linux: it opens ~/.cache/claude-cli-nodejs
		// of every project; kingo moves this project's cache into its own
		// folder (XDG_CACHE_HOME).
		"groups": map[string]any{
			"include": []any{
				"git_config", "node_runtime", "python_runtime", "unlink_protection",
				map[string]string{"name": "linux_sysfs_read", "when": "linux"},
			},
		},
		"workdir": map[string]string{"access": "readwrite"},
		"filesystem": map[string]any{
			"allow": allow,
			"read":  s.Readable,
		},
		"environment": map[string]any{
			"allow_vars": slices.Compact(slices.Sorted(slices.Values(append(append([]string{}, baseVars...), s.Vars...)))),
		},
	}
	var mac []string
	for _, prefix := range s.MachRegister {
		// names with exactly this beginning; no file, no network
		mac = append(mac, fmt.Sprintf(`(allow mach-register (global-name-prefix %q))`, prefix))
	}
	if len(s.Ports) > 0 {
		// The student's dev server for clickthrough --dev, the course's
		// apps. Mac: a rule for exactly each connection; a program in the
		// sandbox cannot listen there (Seatbelt cannot limit listening to
		// one port, so nono's open_port is not used on a Mac). Linux and
		// WSL: open_port, which is limited to these ports there; a program
		// in the sandbox may also listen on them, so the agent can start
		// the dev server (kingo 1.4).
		for _, port := range s.Ports {
			mac = append(mac, fmt.Sprintf(`(allow network-outbound (remote tcp "localhost:%d"))`, port))
		}
	}
	linux, overrides := map[string]any{}, map[string]any{}
	if len(s.Ports) > 0 {
		linux["open_port"] = s.Ports
	}
	if s.OpenLaptop {
		// Mac: open_port 0 is "localhost:*", and nono then lets programs
		// listen too (Seatbelt cannot limit that to a port). Linux: open_port
		// 0 is refused there; Landlock knows ports, not addresses, so every
		// port opens to every address, the internet's too, past nono's proxy,
		// which holds the keys (nono 0.83: sandbox/macos.rs, sandbox/linux.rs).
		// WSL: the network is open anyway.
		overrides["macos"] = map[string]any{"network": map[string]any{"open_port": []int{0}}}
		linux["open_port_range"] = [][2]int{{1, 65535}}
	}
	if len(linux) > 0 {
		overrides["linux"] = map[string]any{"network": linux}
	}
	if len(overrides) > 0 {
		p["platform_overrides"] = overrides
	}
	if len(mac) > 0 {
		p["unsafe_macos_seatbelt_rules"] = mac
	}
	if len(s.Deny) > 0 {
		p["filesystem"].(map[string]any)["deny"] = s.Deny
	}
	switch s.Way {
	case OpenRouter:
		route := map[string]string{
			"upstream":          s.Upstream,
			"credential_key":    "cmd://" + keyCapture,
			"inject_header":     "Authorization",
			"credential_format": "Bearer {}",
		}
		if s.UpstreamCA != "" {
			route["tls_ca"] = s.UpstreamCA
		}
		// nono names the address of its proxy after the route:
		// <ROUTE>_BASE_URL (nono-proxy, server.rs). It also puts its own
		// stand-in for the key into env_var; kingo must not set that
		// variable, or nono's proxy refuses the request.
		name := "openrouter" // OPENROUTER_BASE_URL, for OpenCode
		if s.Agent == "claude" {
			name = "anthropic" // ANTHROPIC_BASE_URL, where Claude Code looks (kingo 1.4)
			route["env_var"] = "ANTHROPIC_AUTH_TOKEN"
		} else {
			route["env_var"] = "OPENROUTER_API_KEY"
		}
		// No allow_domain: the proxy lets every host through; the route only
		// injects the key. With a route nono runs its proxy, and on a Mac it
		// then writes (deny network*), which keeps the agent from Unix
		// sockets too (Docker, Podman): connect(2) to one is network-outbound
		// there (nono 0.83, sandbox/macos.rs). Without a route or a proxy
		// nono allows all network on a Mac, those sockets too. Both ways
		// have one (Login: claude_code_oauth); probe 5 of step 4 found the
		// sockets closed with kc and kcl, and O6 and O7 show it in every
		// mode. Do not drop the route.
		p["network"] = map[string]any{
			"credentials":        []string{name},
			"custom_credentials": map[string]any{name: route},
		}
		p["credential_capture"] = map[string]any{
			keyCapture: map[string]any{"command": s.KeyCommand, "timeout_secs": 5, "cache_ttl_secs": cmp.Or(s.KeyCache, 900)},
		}
	case Login:
		p["network"] = map[string]any{"block": false}
		p["credential_providers"] = map[string]any{
			ClaudeProvider: map[string]any{
				"type": "oauth_capture",
				"token_endpoints": []any{map[string]any{
					"host": "https://platform.claude.com",
					"path": "/v1/oauth/token",
					"response_fields": []any{
						// the stand-in keeps the beginning Claude Code expects of a login token
						map[string]string{"path": "access_token", "kind": "opaque", "format": "sk-ant-oat01-{}"},
						map[string]string{"path": "refresh_token", "kind": "opaque"},
					},
					"request_body":         "auto",
					"request_nonce_fields": []string{"access_token", "refresh_token"},
				}},
				// platform.claude.com too: without it every other address on
				// that host gets 502 from nono (found on 14 Nov 2026; Claude
				// Code first asks /v1/oauth/hello there, nono issue 2394). nono
				// 0.83 can let listed paths pass alone instead
				// (passthrough_paths), without stand-ins turning real on that
				// host. Which paths Claude Code needs there shows only a real
				// login on a laptop, so this waits for one.
				"api_hosts": []string{"https://api.anthropic.com", "https://platform.claude.com"},
			},
		}
		p["credential_routes"] = []any{map[string]string{"name": ClaudeRoute, "provider": ClaudeProvider}}
	}
	// No route to this laptop, not for the apps either (a test's fake model
	// aside): nono then takes the laptop out of NO_PROXY and refuses to
	// have it put back (network.no_proxy: "conflicts with proxy route
	// upstream '127.0.0.1'", CI run 46579953491), and every program that
	// follows the proxy variables reaches every service here through
	// nono's proxy. The apps' ports are in Ports instead (docs/sandbox.md).
	return p
}

// Write puts the profile at path, where kingo points nono, in one step (a
// half written profile was read in 19 of 400 tries in kingo 1.4).
func Write(path string, s Spec) error {
	data, err := json.MarshalIndent(Profile(s), "", "  ")
	if err != nil {
		return err
	}
	if err := fsx.WriteFile(path, append(data, '\n'), 0o644, 0o755); err != nil {
		return fmt.Errorf("kingo-pod cannot write the sandbox profile: %w", err)
	}
	return nil
}
