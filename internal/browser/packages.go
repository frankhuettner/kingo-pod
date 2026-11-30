// Package browser knows what the browser of look and clickthrough needs
// from the system: under Linux some libraries and fonts, which a fresh
// Ubuntu (under WSL too) lacks (kingo 1.4, claude_browser_packages; Frank's
// Windows laptop, 14 Nov 2026).
package browser

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// libraries are the libraries the browser may miss, each with the names of
// its package: Ubuntu 24.04 renamed some (…t64), so the first name this
// Ubuntu knows is taken.
var libraries = map[string][]string{
	"libglib-2.0.so.0":       {"libglib2.0-0t64", "libglib2.0-0"},
	"libgobject-2.0.so.0":    {"libglib2.0-0t64", "libglib2.0-0"},
	"libgio-2.0.so.0":        {"libglib2.0-0t64", "libglib2.0-0"},
	"libnspr4.so":            {"libnspr4"},
	"libnss3.so":             {"libnss3"},
	"libnssutil3.so":         {"libnss3"},
	"libatk-1.0.so.0":        {"libatk1.0-0t64", "libatk1.0-0"},
	"libatk-bridge-2.0.so.0": {"libatk-bridge2.0-0t64", "libatk-bridge2.0-0"},
	"libatspi.so.0":          {"libatspi2.0-0t64", "libatspi2.0-0"},
	"libasound.so.2":         {"libasound2t64", "libasound2"},
	"libdbus-1.so.3":         {"libdbus-1-3"},
	"libX11.so.6":            {"libx11-6"},
	"libXcomposite.so.1":     {"libxcomposite1"},
	"libXdamage.so.1":        {"libxdamage1"},
	"libXext.so.6":           {"libxext6"},
	"libXfixes.so.3":         {"libxfixes3"},
	"libXrandr.so.2":         {"libxrandr2"},
	"libgbm.so.1":            {"libgbm1"},
	"libexpat.so.1":          {"libexpat1"},
	"libxcb.so.1":            {"libxcb1"},
	"libxkbcommon.so.0":      {"libxkbcommon0"},
	"libudev.so.1":           {"libudev1"},
}

// Missing are the packages the browser at path needs and this Linux lacks:
// the libraries ldd does not find, a font for Latin text, and one for
// Korean, Japanese and Chinese (without them a page shows boxes or
// nothing). Linux only; empty when ldd cannot tell.
func Missing(ctx context.Context, path string) []string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "ldd", path).Output()
	known := func(name string) bool {
		return exec.CommandContext(ctx, "apt-cache", "show", name).Run() == nil
	}
	return missing(string(out), known, func(pattern string) bool {
		m, _ := filepath.Glob(pattern)
		return len(m) > 0
	})
}

func missing(ldd string, known func(string) bool, have func(string) bool) []string {
	asked := map[string]bool{} // each name once: apt-cache takes a moment
	ask := func(name string) bool {
		k, ok := asked[name]
		if !ok {
			k = known(name)
			asked[name] = k
		}
		return k
	}
	var need []string
	add := func(name string) {
		if !slices.Contains(need, name) {
			need = append(need, name)
		}
	}
	for _, line := range strings.Split(ldd, "\n") {
		lib, rest, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if !ok || !strings.Contains(rest, "not found") {
			continue
		}
		names := libraries[lib]
		if len(names) == 0 {
			continue
		}
		name := names[0]
		if len(names) > 1 {
			for _, n := range names {
				if ask(n) {
					name = n
					break
				}
			}
		}
		add(name)
	}
	if !have("/usr/share/fonts/truetype/liberation*/*.ttf") {
		add("fonts-liberation")
	}
	if !have("/usr/share/fonts/opentype/noto/NotoSansCJK*") {
		add("fonts-noto-cjk")
	}
	return need
}

// CanInstall reports whether kingo can offer to install them: apt-get and
// sudo are there.
func CanInstall() bool {
	_, err1 := exec.LookPath("apt-get")
	_, err2 := exec.LookPath("sudo")
	return err1 == nil && err2 == nil
}

// InstallLine is the line that installs them, for the student to type.
func InstallLine(pkgs []string) string {
	return "sudo apt-get install -y " + strings.Join(pkgs, " ")
}
