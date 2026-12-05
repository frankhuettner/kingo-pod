package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/sandbox"
)

// kp login: the Claude login of kpcl and kpcyl, to see and to end (plan of
// step 6, part 6h; Frank, 5 Dec 2026: "Jetzt, nur für Claude"; kingo 1.x had
// kingo claude --logout). OpenCode with a ChatGPT login (kpol) comes after
// v2.0.0: at the login OpenCode checks the signature of OpenAI's ID token,
// which nono always replaces (Skizze, "kpol: P1 scheitert schon im
// Quellcode").
func (a *App) loginCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "login [logout]",
		Short: "your Claude login for kpcl: see it, or log out",
		Long: "Your Claude login for kpcl and kpcyl. Without one, kpcl asks you to log in.\n" +
			"In a terminal, kp login asks whether to log out. The direct forms:\n" +
			"  kp login          whether this laptop has your Claude login\n" +
			"  kp login logout   log out: kingo-pod forgets your login on this laptop",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.login(args)
		},
	}
}

func (a *App) login(args []string) error {
	what := ""
	if len(args) > 0 {
		what = args[0]
	}
	switch what {
	case "logout":
		return a.logout()
	case "":
	default:
		return usageError{fmt.Sprintf("kp login takes logout, or nothing, not %q", what)}
	}
	if !a.claudeLogin() {
		fmt.Fprintln(a.Out, "This laptop has no Claude login for kpcl. kpcl asks you to log in when it starts.")
		return nil
	}
	fmt.Fprintln(a.Out, "This laptop has your Claude login for kpcl and kpcyl.")
	if !a.interactive() {
		fmt.Fprintln(a.Out, "To log out, run: kp login logout")
		return nil
	}
	yes, err := a.confirmWith("Log out of Claude?", "kingo-pod forgets your login on this laptop. Your Claude account stays as it is. kpcl then asks you to log in again.")
	if err != nil {
		return err
	}
	if !yes {
		fmt.Fprintln(a.Out, "Nothing changed.")
		return nil
	}
	return a.logout()
}

// logout forgets the Claude login: the real tokens in nono's file and the
// stand-ins in kingo's folders. nono keeps the real ones as plain text for
// 90 days and has no command to forget them (sandbox.LoginStore).
func (a *App) logout() error {
	// a session with the login would write the tokens back into nono's file
	if a.loginBusy() {
		return errors.New("a session with your Claude login is open. Close it first, then log out")
	}
	unlock, err := a.loginLock()
	if err != nil {
		return err
	}
	defer unlock()
	gone, err := sandbox.ForgetLogin(sandbox.LoginStore(a.Getenv, a.Places.Home), sandbox.ClaudeProvider, sandbox.ClaudeRoute)
	if err != nil {
		return fmt.Errorf("%w. kingo-pod did not log you out. Send this line and the output of kp status --all to your teacher", err)
	}
	removed := 0
	for _, f := range a.claudeLoginFiles() {
		err := os.Remove(f)
		switch {
		case err == nil:
			removed++
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("kingo-pod could not delete %s: %w", a.short(f), err)
		}
	}
	a.Log.Info("logout", "tokens", gone, "files", removed)
	if gone == 0 && removed == 0 {
		fmt.Fprintln(a.Out, "This laptop had no Claude login for kpcl. Nothing changed.")
		return nil
	}
	fmt.Fprintln(a.Out, "✓ kingo-pod logged you out of Claude on this laptop. kpcl asks you to log in again when it starts.")
	return nil
}

// claudeLoginFiles are where kpcl's stand-ins for the login may lie: the
// shared file, and each project's, which is a link to it, or a file where
// Claude Code wrote its login in the link's place (agent.makeLink keeps
// such a file).
func (a *App) claudeLoginFiles() []string {
	shared := agent.LoginDir(a.Places)
	out := []string{filepath.Join(shared, ".credentials.json")}
	entries, _ := os.ReadDir(filepath.Dir(shared))
	for _, e := range entries {
		if e.IsDir() && e.Name() != filepath.Base(shared) {
			out = append(out, filepath.Join(filepath.Dir(shared), e.Name(), ".credentials.json"))
		}
	}
	return out
}

// claudeLogin reports whether one of those files holds a login.
func (a *App) claudeLogin() bool {
	for _, f := range a.claudeLoginFiles() {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// loginFile is where a session with the login writes kingo's process
// number: one session with it at a time (loginLock).
func (a *App) loginFile() string { return filepath.Join(a.Places.State, "claude-login.lock") }

// loginBusy reports whether a session with the login runs now.
func (a *App) loginBusy() bool {
	data, err := os.ReadFile(a.loginFile())
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return err == nil && pid > 0 && pid != os.Getpid() && syscall.Kill(pid, 0) == nil
}

// loginLock allows one session with the login at a time: two break each
// other's login (nono issues 2087 and 2299; kingo 1.4). nono 0.83 has no
// fix yet: each sandbox writes all the tokens it holds over nono's file.
func (a *App) loginLock() (func(), error) {
	if a.loginBusy() {
		return nil, errors.New("a session with your login is open already. Close it first, because two sessions with the same login break each other's login")
	}
	if err := os.MkdirAll(a.Places.State, 0o700); err != nil {
		return nil, err
	}
	path := a.loginFile()
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return nil, err
	}
	return func() { os.Remove(path) }, nil
}
