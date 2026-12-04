// Package shell writes kingo's lines into the file a new terminal reads:
// ~/.zshrc for zsh; for bash ~/.bashrc, on a Mac ~/.bash_profile. The
// lines put ~/.local/bin on the PATH, define the shortcuts kc … koy, and
// turn on Tab completion. It follows kingo 1.4's `kingo shortcuts`
// (shortcuts_rc, shortcuts_write, shortcuts_taken): one marked block,
// nothing else in the file changes, and a copy of the file first.
package shell

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/block"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The marks of kingo's block. kingo 1.x used "# >>> kingo shortcuts >>>";
// its block, if a student still has it, stays, and kingo 2's comes after it.
const (
	Start = "# >>> kingo-pod >>>"
	End   = "# <<< kingo-pod <<<"
	Old   = "# >>> kingo shortcuts >>>"
)

// skip is set while kingo asks the shell which names mean something
// there: kingo's own block steps aside. Not kingo 1.x's KINGO_SHORTCUTS_SKIP,
// so that the shortcuts of kingo 1.x count as taken.
const skip = "KINGO2_PROBE"

// Names are what the block defines, in its order: kingo itself (so that an
// old alias or function named kingo does not hide it), and the shortcuts.
var Names = []string{"kp", "kpc", "kpcy", "kpcl", "kpcyl", "kpo", "kpoy"}

// UnknownShellError: kingo writes its lines for zsh and bash only.
type UnknownShellError struct{ Shell string }

func (e UnknownShellError) Error() string {
	if e.Shell == "" {
		return "kingo-pod writes its shortcuts for zsh and bash, and your shell is not set"
	}
	return fmt.Sprintf("kingo-pod writes its shortcuts for zsh and bash, and your shell is %s", filepath.Base(e.Shell))
}

// RC is the file a new terminal of this shell reads, and the shell's kind
// ("zsh" or "bash"). On a Mac, Terminal starts a login shell, and bash
// reads ~/.bash_profile then, not ~/.bashrc.
func RC(shellPath, home, zdotdir, goos string) (string, string, error) {
	switch filepath.Base(shellPath) {
	case "zsh":
		dir := home
		if zdotdir != "" && filepath.IsAbs(zdotdir) {
			dir = zdotdir
		}
		return filepath.Join(dir, ".zshrc"), "zsh", nil
	case "bash":
		if goos == "darwin" {
			return filepath.Join(home, ".bash_profile"), "bash", nil
		}
		return filepath.Join(home, ".bashrc"), "bash", nil
	}
	return "", "", UnknownShellError{shellPath}
}

// Files are all the files kingo may have written its block into.
func Files(home, zdotdir string) []string {
	zsh := filepath.Join(home, ".zshrc")
	if zdotdir != "" && filepath.IsAbs(zdotdir) {
		zsh = filepath.Join(zdotdir, ".zshrc")
	}
	return []string{zsh, filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile")}
}

// Quote puts s in single quotes for sh, zsh and bash.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Body is the block's lines for one kind of shell. kingo is the program
// (~/.local/bin/kingo); names are those the student wants; completion
// turns on Tab completion for kingo, and folders after the shortcuts.
func Body(kind, kingo string, names []string, completion bool) string {
	bin, q := Quote(filepath.Dir(kingo)), Quote(kingo)
	var b strings.Builder
	b.WriteString("# kingo-pod writes these lines. To change them: kp setup. To take them out: kp uninstall\n")
	// macOS has no ~/.local/bin on the PATH (/etc/paths), Ubuntu only when
	// the folder was there at login (Skizze, Runde 2).
	fmt.Fprintf(&b, "case \":$PATH:\" in *:%s:*) ;; *) export PATH=%s:\"$PATH\" ;; esac\n", bin, bin)
	var short []string
	for _, n := range names {
		if n != "kp" {
			short = append(short, n)
		}
	}
	if len(names) == 0 && !completion {
		return b.String()
	}
	// Skipped while kingo asks the shell which names mean something there.
	b.WriteString("if [ -z \"${" + skip + ":-}\" ]; then\n")
	if len(names) > 0 {
		// || true: unalias fails for a name that is no alias, and a startup
		// file with set -e would close the terminal
		fmt.Fprintf(&b, "  unalias %s 2>/dev/null || true\n", strings.Join(names, " "))
		for _, n := range names {
			if n == "kp" {
				fmt.Fprintf(&b, "  function kp { %s \"$@\"; }\n", q)
			} else {
				fmt.Fprintf(&b, "  function %s { %s %s \"$@\"; }\n", n, q, n)
			}
		}
	}
	if completion {
		switch kind {
		case "zsh":
			fmt.Fprintf(&b, "  if [ -x %s ]; then\n", q)
			// compinit, if nothing before kingo started it; -i: no question
			// about folders other users can write to
			b.WriteString("    (( $+functions[compdef] )) || { autoload -Uz compinit && compinit -i; }\n")
			fmt.Fprintf(&b, "    eval \"$(%s completion zsh)\"\n", q)
			if len(short) > 0 {
				fmt.Fprintf(&b, "    compdef _directories %s\n", strings.Join(short, " "))
			}
			b.WriteString("  fi\n")
		case "bash":
			// cobra's script for bash needs bash 4; a Mac has bash 3.2
			fmt.Fprintf(&b, "  if [ -x %s ] && [ \"${BASH_VERSINFO[0]:-0}\" -ge 4 ]; then\n", q)
			fmt.Fprintf(&b, "    eval \"$(%s completion bash)\"\n", q)
			b.WriteString("  fi\n")
			if len(short) > 0 {
				fmt.Fprintf(&b, "  complete -d %s\n", strings.Join(short, " "))
			}
		}
	}
	b.WriteString("fi\n")
	return b.String()
}

// Result says what Write did.
type Result struct {
	Changed bool   // the file is different now
	Made    bool   // kingo made the file
	Backup  string // a copy of the file as it was before
	From    string // bash: the file kingo's new ~/.bash_profile reads first
}

// Write puts kingo's block with body into rc; an empty body takes it out.
// A file that is a link (to the student's dotfiles) stays a link; kingo
// writes the file it leads to.
func Write(rc, body string, now time.Time) (Result, error) {
	target := rc
	if fi, err := os.Lstat(rc); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		r, err := filepath.EvalSymlinks(rc)
		if err != nil {
			to, _ := os.Readlink(rc)
			return Result{}, fmt.Errorf("it is a link to %s, which is not there; kingo-pod changed nothing", to)
		}
		target = r
	}
	old, err := os.ReadFile(target)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Result{}, err
	}
	text, err := block.Set(string(old), Start, End, body)
	if err != nil {
		return Result{}, err
	}
	if text == string(old) {
		return Result{}, nil
	}
	var res Result
	mode := os.FileMode(0o644)
	if exists {
		if fi, err := os.Stat(target); err == nil {
			mode = fi.Mode().Perm()
		}
		if mode&0o200 == 0 {
			return Result{}, errors.New("it is read-only, so kingo-pod changed nothing")
		}
		if res.Backup, err = backup(rc, old, mode, now); err != nil {
			return Result{}, fmt.Errorf("kingo-pod could not make a copy of %s first, and changed nothing: %w", rc, err)
		}
	} else {
		res.Made = true
		// bash reads only the first of these files: a new ~/.bash_profile
		// would end the reading of the other one (kingo 1.4).
		if filepath.Base(rc) == ".bash_profile" {
			for _, f := range []string{".bash_login", ".profile"} {
				if fi, err := os.Stat(filepath.Join(filepath.Dir(rc), f)); err == nil && fi.Mode().IsRegular() {
					text = fmt.Sprintf("# bash reads only the first of ~/.bash_profile, ~/.bash_login and ~/.profile. It read ~/%s before kingo-pod made this file:\n[ -r ~/%s ] && . ~/%s\n\n", f, f, f) + text
					res.From = f
					break
				}
			}
		}
	}
	if err := fsx.WriteFile(target, []byte(text), mode, 0o755); err != nil {
		return Result{}, err
	}
	res.Changed = true
	return res, nil
}

// backup keeps the file as it was, next to it: ~/.zshrc.kingo-backup-20270302-114000.
func backup(rc string, old []byte, mode os.FileMode, now time.Time) (string, error) {
	base := rc + ".kingo-pod-backup-" + now.Format("20060102-150405")
	for i := 1; ; i++ {
		path := base
		if i > 1 {
			path = fmt.Sprintf("%s-%d", base, i)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(old)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return path, err
	}
}

// Have are the names in kingo's block of rc now: the student said yes to
// each of them before.
func Have(rc string) ([]string, error) {
	names, _, err := Block(rc)
	return names, err
}

// Block reports whether rc has kingo's block, and the names in it; a block
// may have none, when the student kept their own for each.
func Block(rc string) (names []string, found bool, err error) {
	data, err := os.ReadFile(rc)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var body string
	body, found, err = block.Get(string(data), Start, End)
	if err != nil || !found {
		return nil, false, err
	}
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if f := strings.Fields(l); len(f) >= 3 && f[0] == "function" && f[2] == "{" {
			out = append(out, f[1])
		}
	}
	return out, true, nil
}

// Probe asks a shell what names mean there.
type Probe struct {
	Shell string   // the student's shell ($SHELL)
	Kind  string   // "zsh" or "bash"
	Home  string   // the home folder
	Env   []string // the environment of a new terminal
	GOOS  string
	RC    string        // the startup file kingo writes to
	Own   string        // the kingo program: a command that is this one is not taken
	Wait  time.Duration // how long the shell may take; 0: 10 s
}

// Taken returns the names that mean something in the student's shell
// already, each with what it is there ("kc is an alias for claude"). kingo
// asks the shell itself, started as a new terminal starts it, without
// kingo 2's block; aliases and functions live only there. late is true when
// the shell did not answer in time or ended early: then kingo looked in the
// startup file and on the PATH.
func (p Probe) Taken(ctx context.Context, names []string) (taken map[string]string, late bool) {
	taken = map[string]string{}
	seen := map[string]bool{}
	if out, ok := p.ask(ctx, names); ok {
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			f := strings.SplitN(sc.Text(), " ", 5)
			if len(f) < 5 || f[0] != "KINGO-HAS" || !slices.Contains(names, f[1]) || seen[f[1]] {
				continue
			}
			n, kind, path, what := f[1], f[2], f[3], f[4]
			seen[n] = true
			if (kind == "command" || kind == "file" || kind == "hashed") && p.same(path) {
				continue
			}
			taken[n] = strings.TrimSpace(what)
		}
	} else {
		// Like kingo 1.4: then the startup file itself, for aliases and
		// functions written there.
		late = true
		for n, what := range p.definedIn(names) {
			seen[n] = true
			taken[n] = what
		}
	}
	for _, n := range names {
		if seen[n] {
			continue
		}
		if path := LookPath(n, Getenv(p.Env, "PATH")); path != "" && !p.same(path) {
			taken[n] = n + " is " + path
		}
	}
	return taken, late
}

// definedIn finds the names that the startup file defines outside kingo
// 2's block: as aliases or functions.
func (p Probe) definedIn(names []string) map[string]string {
	out := map[string]string{}
	if p.RC == "" {
		return out
	}
	data, err := os.ReadFile(p.RC)
	if err != nil {
		return out
	}
	text, err := block.Set(string(data), Start, End, "")
	if err != nil {
		text = string(data)
	}
	for _, n := range names {
		q := regexp.QuoteMeta(n)
		re := regexp.MustCompile(`(?m)^\s*(alias\s+(-g\s+)?` + q + `=|function\s+` + q + `\b|` + q + `\s*\(\s*\))`)
		if re.MatchString(text) {
			out[n] = fmt.Sprintf("%s is defined in %s", n, filepath.Base(p.RC))
		}
	}
	return out
}

// ask runs the probe in the student's shell; ok is false when it did not
// answer in time, or ended before the probe's last line (a startup file
// with exit or exec tmux).
func (p Probe) ask(ctx context.Context, names []string) ([]byte, bool) {
	list := strings.Join(names, " ")
	var probe string
	switch p.Kind {
	case "zsh":
		// Without any startup file, zsh offers its setup for new users, and
		// there is nothing of the student's to find (kingo 1.4).
		zd := Getenv(p.Env, "ZDOTDIR")
		if zd == "" {
			zd = p.Home
		}
		found := false
		for _, f := range []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"} {
			if _, err := os.Stat(filepath.Join(zd, f)); err == nil {
				found = true
			}
		}
		if !found {
			return nil, true
		}
		probe = `for n in ` + list + `; do w=$(whence -w -- $n 2>/dev/null) || continue; print -r -- "KINGO-HAS $n ${w##*: } $(whence -p -- $n 2>/dev/null || print -- -) $(whence -v -- $n 2>/dev/null)"; done; print -r -- ` + probeEnd
	case "bash":
		probe = `for n in ` + list + `; do t=$(type -t -- "$n" 2>/dev/null) || continue; echo "KINGO-HAS $n $t $(type -P -- "$n" 2>/dev/null || echo -) $(type -- "$n" 2>/dev/null | head -n 1)"; done; echo ` + probeEnd
	default:
		return nil, true
	}
	wait := p.Wait
	if wait == 0 {
		wait = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	args := []string{"+m"}
	if p.GOOS == "darwin" {
		args = append(args, "-l") // Terminal on a Mac starts a login shell
	}
	args = append(args, "-i", "-c", probe)
	cmd := exec.CommandContext(ctx, p.Shell, args...)
	cmd.Env = append(withHome(p.Env, p.Home), skip+"=1")
	cmd.Dir = p.Home
	// A file, not a pipe: a program the startup file leaves running would
	// hold a pipe open, and kingo would wait for it (kingo 1.4 used a file too).
	f, err := os.CreateTemp("", "kingo-probe-*")
	if err != nil {
		return nil, false
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd.Stdout = f
	// its own session: an interactive shell must not take the terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) } // an interactive shell ignores SIGTERM
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	cmd.Wait()
	// what the startup file left running (sleep 100 &, an ssh agent)
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	out, err := os.ReadFile(f.Name())
	if err != nil || ctx.Err() != nil || !bytes.Contains(out, []byte(probeEnd+"\n")) {
		return nil, false
	}
	return out, true
}

// probeEnd is the probe's last line: without it, the shell did not get there.
const probeEnd = "KINGO-PROBE-END"

func (p Probe) same(path string) bool {
	if path == "" || path == "-" || p.Own == "" {
		return false
	}
	a, err1 := filepath.EvalSymlinks(path)
	b, err2 := filepath.EvalSymlinks(p.Own)
	return err1 == nil && err2 == nil && a == b
}

// Getenv is a variable of env (KEY=value lines), the last one if twice.
func Getenv(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

func withHome(env []string, home string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "HOME=") {
			out = append(out, kv)
		}
	}
	return append(out, "HOME="+home)
}

// LookPath finds the program name on path, a PATH: the first regular file
// there that may run.
func LookPath(name, path string) string {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	return ""
}
