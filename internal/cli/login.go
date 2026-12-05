package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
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
	unlock, err := a.loginLock("a session with your Claude login is open. Close it first, then log out")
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

// claudeLogin reports whether this laptop holds a Claude login: real
// tokens in nono's file, which outlive Claude Code's own /logout (code
// review of 6o), or one of those files with Claude Code's claudeAiOauth and
// a token. A file without one, such as {}, is no login (code review of 6h).
// A file kingo-pod cannot read counts, so that kp login offers to log out
// of it, and logout says what is wrong with it.
func (a *App) claudeLogin() bool {
	if has, err := sandbox.HasLogin(sandbox.LoginStore(a.Getenv, a.Places.Home), sandbox.ClaudeProvider, sandbox.ClaudeRoute); has || err != nil {
		return true
	}
	for _, f := range a.claudeLoginFiles() {
		if fi, err := os.Stat(f); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return true
		}
		var v struct {
			ClaudeAiOauth *struct{ AccessToken, RefreshToken string } `json:"claudeAiOauth"`
		}
		if json.Unmarshal(data, &v) != nil {
			return true
		}
		if o := v.ClaudeAiOauth; o != nil && (o.AccessToken != "" || o.RefreshToken != "") {
			return true
		}
	}
	return false
}

// loginFile is the lock of a session with the login: kingo-pod holds it
// while it waits for the session, and the system lets go of it when
// kingo-pod ends, also when it is killed. A process number in the file, as
// before, outlived a killed kingo-pod and could later name another program
// (code review of 6h). As with the number, a sandbox that outlives a
// killed kingo-pod holds no lock.
func (a *App) loginFile() string { return filepath.Join(a.Places.State, "claude-login.lock") }

// loginLock allows one session with the login at a time: two break each
// other's login (nono issues 2087 and 2299; kingo 1.4). nono 0.83 has no
// fix yet: each sandbox writes all the tokens it holds over nono's file.
// Logout takes it too. While a session holds it, the error is busy, the
// caller's words.
func (a *App) loginLock(busy string) (unlock func(), err error) {
	unlock, err = fsx.TryLock(a.loginFile())
	if errors.Is(err, fsx.ErrHeld) {
		return nil, errors.New(busy)
	}
	if err != nil {
		return nil, fmt.Errorf("kingo-pod could not take the lock of the Claude login, %s: %w", a.short(a.loginFile()), err)
	}
	return unlock, nil
}
