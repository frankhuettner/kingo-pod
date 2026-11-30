// Package rightclick makes kingo's entries in the right-click menu of a
// folder in the Finder: Quick Actions in ~/Library/Services/, which need no
// admin and no Apple account, and show up flat under "Quick Actions"
// (Skizze, Runde 2; a submenu would need a signed Finder extension). Each
// entry runs `kingo right-click <shortcut> <folder>`, and kingo opens
// Terminal with the shortcut in that folder.
//
// The files follow Apple's own Quick Actions in /System/Library/Services:
// "Show Map" for the shell script, "Encode Selected Video Files" for what
// the Finder hands over (macOS 27.2).
package rightclick

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Entry is one entry of the menu.
type Entry struct{ Name, Title string }

// Entries are the entries of step 2, in the order of the menu (Skizze,
// Runde 29); the two for OpenCode with login come with `kol`.
var Entries = []Entry{
	{"kc", "kingo: Claude Code"},
	{"kcy", "kingo: Claude Code, no questions"},
	{"kcl", "kingo: Claude Code, with login"},
	{"kcyl", "kingo: Claude Code, with login, no questions"},
	{"ko", "kingo: OpenCode"},
	{"koy", "kingo: OpenCode, no questions"},
}

// Title is the entry's text in the menu.
func Title(name string) string {
	for _, e := range Entries {
		if e.Name == name {
			return e.Title
		}
	}
	return ""
}

// Dir is where a Mac looks for the user's Quick Actions.
func Dir(home string) string { return filepath.Join(home, "Library", "Services") }

// idPrefix marks kingo's own bundles; kingo removes no other.
const idPrefix = "io.huettner.kingo."

// Bundle is the entry's file in Dir: the title, without the colon (the
// Finder shows a colon in a name as a slash).
func Bundle(e Entry) string {
	return "kingo - " + strings.TrimPrefix(e.Title, "kingo: ") + ".workflow"
}

// Write makes the entries named in want and takes kingo's other entries
// out. It returns the titles it made and the bundles it took out.
func Write(home, kingo string, want []string) (made, removed []string, err error) {
	dir := Dir(home)
	keep := map[string]bool{}
	for _, e := range Entries {
		if !slices.Contains(want, e.Name) {
			continue
		}
		path := filepath.Join(dir, Bundle(e))
		keep[path] = true
		changed, err := writeBundle(path, e, kingo)
		if err != nil {
			return made, removed, fmt.Errorf("kingo could not make the right-click entry %q: %w", e.Title, err)
		}
		if changed {
			made = append(made, e.Title)
		}
	}
	mine, err := Mine(home)
	if err != nil {
		return made, removed, err
	}
	for _, path := range mine {
		if keep[path] {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return made, removed, err
		}
		removed = append(removed, filepath.Base(path))
	}
	return made, removed, nil
}

// Mine are kingo's bundles in Dir, also those of older names.
func Mine(home string) ([]string, error) {
	entries, err := os.ReadDir(Dir(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".workflow") {
			continue
		}
		path := filepath.Join(Dir(home), e.Name())
		data, err := os.ReadFile(filepath.Join(path, "Contents", "Info.plist"))
		if err == nil && strings.Contains(string(data), "<string>"+idPrefix) {
			out = append(out, path)
		}
	}
	return out, nil
}

// writeBundle writes the bundle in one step: a new folder next to it,
// then renamed into place.
func writeBundle(path string, e Entry, kingo string) (bool, error) {
	files := map[string]string{
		"Info.plist":     infoPlist(e),
		"document.wflow": document(e, kingo),
	}
	same := true
	for name, text := range files {
		old, err := os.ReadFile(filepath.Join(path, "Contents", name))
		same = same && err == nil && string(old) == text
	}
	if same {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(path), ".kingo-*.workflow")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	if err := os.Mkdir(filepath.Join(tmp, "Contents"), 0o755); err != nil {
		return false, err
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(tmp, "Contents", name), []byte(text), 0o644); err != nil {
			return false, err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return false, err
	}
	if err := os.RemoveAll(path); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}

// esc makes s text of a plist: only &, < and > need it, as in Apple's own
// files (Show Map has its quotes as they are).
func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Script is what the entry runs, with the folders the Finder hands over as
// its arguments.
func Script(e Entry, kingo string) string {
	return "exec " + quote(kingo) + " right-click " + e.Name + ` "$@"`
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func infoPlist(e Entry) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en_US</string>
	<key>CFBundleIdentifier</key>
	<string>` + idPrefix + e.Name + `</string>
	<key>CFBundleName</key>
	<string>` + esc(e.Title) + `</string>
	<key>CFBundleShortVersionString</key>
	<string>1.0</string>
	<key>NSServices</key>
	<array>
		<dict>
			<key>NSMenuItem</key>
			<dict>
				<key>default</key>
				<string>` + esc(e.Title) + `</string>
			</dict>
			<key>NSMessage</key>
			<string>runWorkflowAsService</string>
			<key>NSRequiredContext</key>
			<dict>
				<key>NSApplicationIdentifier</key>
				<string>com.apple.finder</string>
			</dict>
			<key>NSSendFileTypes</key>
			<array>
				<string>public.folder</string>
			</array>
		</dict>
	</array>
</dict>
</plist>
`
}

// uuid is a fixed id per entry and part, so that writing again changes nothing.
func uuid(name, part string) string {
	h := sha256.Sum256([]byte("kingo right-click " + name + " " + part))
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16]))
}

func document(e Entry, kingo string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>AMApplicationBuild</key>
	<string>346</string>
	<key>AMApplicationVersion</key>
	<string>2.3</string>
	<key>AMDocumentVersion</key>
	<string>2</string>
	<key>actions</key>
	<array>
		<dict>
			<key>action</key>
			<dict>
				<key>AMAccepts</key>
				<dict>
					<key>Container</key>
					<string>List</string>
					<key>Optional</key>
					<true/>
					<key>Types</key>
					<array>
						<string>com.apple.cocoa.string</string>
					</array>
				</dict>
				<key>AMActionVersion</key>
				<string>2.0.3</string>
				<key>AMApplication</key>
				<array>
					<string>Automator</string>
				</array>
				<key>AMParameterProperties</key>
				<dict>
					<key>COMMAND_STRING</key>
					<dict/>
					<key>CheckedForUserDefaultShell</key>
					<dict/>
					<key>inputMethod</key>
					<dict/>
					<key>shell</key>
					<dict/>
					<key>source</key>
					<dict/>
				</dict>
				<key>AMProvides</key>
				<dict>
					<key>Container</key>
					<string>List</string>
					<key>Types</key>
					<array>
						<string>com.apple.cocoa.string</string>
					</array>
				</dict>
				<key>ActionBundlePath</key>
				<string>/System/Library/Automator/Run Shell Script.action</string>
				<key>ActionName</key>
				<string>Run Shell Script</string>
				<key>ActionParameters</key>
				<dict>
					<key>COMMAND_STRING</key>
					<string>` + esc(Script(e, kingo)) + `</string>
					<key>CheckedForUserDefaultShell</key>
					<true/>
					<key>inputMethod</key>
					<integer>1</integer>
					<key>shell</key>
					<string>/bin/bash</string>
					<key>source</key>
					<string></string>
				</dict>
				<key>BundleIdentifier</key>
				<string>com.apple.RunShellScript</string>
				<key>CFBundleVersion</key>
				<string>2.0.3</string>
				<key>CanShowSelectedItemsWhenRun</key>
				<false/>
				<key>CanShowWhenRun</key>
				<true/>
				<key>Category</key>
				<array>
					<string>AMCategoryUtilities</string>
				</array>
				<key>Class Name</key>
				<string>RunShellScriptAction</string>
				<key>InputUUID</key>
				<string>` + uuid(e.Name, "input") + `</string>
				<key>Keywords</key>
				<array>
					<string>Shell</string>
					<string>Script</string>
					<string>Command</string>
					<string>Run</string>
					<string>Unix</string>
				</array>
				<key>OutputUUID</key>
				<string>` + uuid(e.Name, "output") + `</string>
				<key>UUID</key>
				<string>` + uuid(e.Name, "action") + `</string>
				<key>UnlocalizedApplications</key>
				<array>
					<string>Automator</string>
				</array>
				<key>arguments</key>
				<dict>
					<key>0</key>
					<dict>
						<key>default value</key>
						<integer>0</integer>
						<key>name</key>
						<string>inputMethod</string>
						<key>required</key>
						<string>0</string>
						<key>type</key>
						<string>0</string>
						<key>uuid</key>
						<string>0</string>
					</dict>
					<key>1</key>
					<dict>
						<key>default value</key>
						<string></string>
						<key>name</key>
						<string>source</string>
						<key>required</key>
						<string>0</string>
						<key>type</key>
						<string>0</string>
						<key>uuid</key>
						<string>1</string>
					</dict>
					<key>2</key>
					<dict>
						<key>default value</key>
						<false/>
						<key>name</key>
						<string>CheckedForUserDefaultShell</string>
						<key>required</key>
						<string>0</string>
						<key>type</key>
						<string>0</string>
						<key>uuid</key>
						<string>2</string>
					</dict>
					<key>3</key>
					<dict>
						<key>default value</key>
						<string></string>
						<key>name</key>
						<string>COMMAND_STRING</string>
						<key>required</key>
						<string>0</string>
						<key>type</key>
						<string>0</string>
						<key>uuid</key>
						<string>3</string>
					</dict>
					<key>4</key>
					<dict>
						<key>default value</key>
						<string>/bin/sh</string>
						<key>name</key>
						<string>shell</string>
						<key>required</key>
						<string>0</string>
						<key>type</key>
						<string>0</string>
						<key>uuid</key>
						<string>4</string>
					</dict>
				</dict>
				<key>isViewVisible</key>
				<true/>
				<key>location</key>
				<string>309.500000:631.000000</string>
				<key>nibPath</key>
				<string>/System/Library/Automator/Run Shell Script.action/Contents/Resources/en.lproj/main.nib</string>
			</dict>
			<key>isViewVisible</key>
			<true/>
		</dict>
	</array>
	<key>connectors</key>
	<dict/>
	<key>workflowMetaData</key>
	<dict>
		<key>serviceApplicationBundleID</key>
		<string>com.apple.finder</string>
		<key>serviceApplicationPath</key>
		<string>/System/Library/CoreServices/Finder.app</string>
		<key>serviceInputTypeIdentifier</key>
		<string>com.apple.Automator.fileSystemObject.folder</string>
		<key>serviceOutputTypeIdentifier</key>
		<string>com.apple.Automator.nothing</string>
		<key>serviceProcessesInput</key>
		<integer>0</integer>
		<key>workflowTypeIdentifier</key>
		<string>com.apple.Automator.servicesMenu</string>
	</dict>
</dict>
</plist>
`
}

// Command is the file Terminal opens: it removes itself, goes to the
// folder and starts the shortcut there. A .command file opens in Terminal
// without the permission to control Terminal that a script would need
// (plan, gap 8; to be checked on a Mac).
func Command(name, folder, kingo string) string {
	return "#!/bin/sh\n" +
		"# kingo's right-click: " + name + " in the folder below. This file removes itself.\n" +
		"rm -f -- \"$0\"\n" +
		"cd -- " + quote(folder) + " || exit 1\n" +
		"exec " + quote(kingo) + " " + name + " " + quote(folder) + "\n"
}
