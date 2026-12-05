package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/settings"
	"github.com/frankhuettner/kingo-pod/v2/internal/shell"
	"github.com/frankhuettner/kingo-pod/v2/internal/update"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// kingo update gets the newest kingo and then, as that kingo, its agents
// (plan of step 2, part 2f). It never goes back to an older kingo
// (Skizze, Runde 27: "Nie zurück").

// updateSource is install.sh of the curl line; a test may name its own,
// on this laptop only (KINGO_UPDATE_FROM=file:///… or http://127.0.0.1:…).
func (a *App) updateSource() string {
	return cmp.Or(a.localEnv("KINGO_UPDATE_FROM"), update.Source)
}

// installFrom is where the programs of a release are; as in install.sh,
// KINGO_INSTALL_FROM names the CI's own build (here: on this laptop only).
func (a *App) installFrom() string { return a.localEnv("KINGO_INSTALL_FROM") }

// localEnv is the variable when it names an address on this laptop, else "".
func (a *App) localEnv(name string) string {
	if v := a.Getenv(name); onThisLaptop(v, true) {
		return v
	}
	return ""
}

func (a *App) updateCmd() *cobra.Command {
	var programs, next bool
	cmd := &cobra.Command{
		Use:         "update",
		Short:       "get the newest kingo-pod, its agents and your course",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !programs {
				done, err := a.updateSelf(c.Context(), next)
				if err != nil {
					return err
				}
				if done {
					// the new kingo knows its own agents
					return a.Restart(a.Places.Program(), []string{"kp", "update", "--programs"})
				}
			}
			err := a.updatePrograms(c.Context())
			if cerr := a.updateCourses(c.Context()); err == nil {
				err = cerr
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&programs, "programs", false, "only the agents and kingo-pod's lines (the new kingo-pod runs this)")
	cmd.Flags().MarkHidden("programs")
	cmd.Flags().BoolVar(&next, "next", false, "get test versions of kingo-pod too, until the next release")
	return cmd
}

// updateSelf puts the newest kingo in place of this one; done means it did.
// A release gets releases only; a pre-release, or one that asks for next,
// the next pre-release too (Frank, 3 Dec 2026: "Die Version entscheidet").
func (a *App) updateSelf(ctx context.Context, next bool) (done bool, err error) {
	v := version.Version
	if !version.Valid(v) {
		fmt.Fprintf(a.Out, "This kingo-pod is a build of its own (%s), so kp update leaves it as it is.\n", v)
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ask, cancelAsk := context.WithTimeout(ctx, 20*time.Second)
	s, answered, err := update.Newest(ask, a.HTTP, a.updateSource())
	cancelAsk()
	switch {
	case err != nil && answered.IsZero():
		return false, fmt.Errorf("kingo-pod could not find out which kingo-pod is the newest: %v. Check the internet connection, then try again", err)
	case err != nil:
		return false, fmt.Errorf("GitHub answered, but kingo-pod could not read which kingo-pod is the newest: %v. Try again later. If the error stays, tell your teacher", err)
	}
	r := s.For(v, next)
	c, err := version.Compare(r.Version, v)
	if err != nil {
		return false, err
	}
	if c <= 0 {
		fmt.Fprintf(a.Out, "✓ kingo-pod %s is the newest.\n", v)
		if next && s.Next.Version == "" {
			fmt.Fprintln(a.Out, "  There is no test version of a newer kingo-pod now.")
		}
		return false, nil
	}
	dest := a.Places.Program()
	if _, err := os.Stat(dest); err != nil {
		return false, fmt.Errorf("kingo-pod %s is out, but there is no kingo-pod in %s to replace. Install it with the line from your teacher", r.Version, a.short(a.Places.Bin))
	}
	platform := versions.Platform()
	src := update.From(a.installFrom(), r.Version) + "/kp-" + platform
	if a.DryRun() {
		fmt.Fprintf(a.Out, "dry run: kingo-pod would put kingo-pod %s from %s in place of %s (%s)\n", r.Version, src, a.short(dest), v)
		return false, nil
	}
	fmt.Fprintf(a.Out, "kingo-pod is downloading its new version %s …\n", r.Version)
	if err := update.Replace(ctx, a.HTTP, src, r.Version, r.SHA256[platform], dest); err != nil {
		return false, fmt.Errorf("kingo-pod could not update itself and stays at version %s: %w", v, err)
	}
	a.Log.Info("updated", "from", v, "to", r.Version)
	fmt.Fprintf(a.Out, "✓ kingo-pod is now version %s. Before, it was version %s.\n", r.Version, v)
	return true, nil
}

// updatePrograms gets the agents this kingo works with, and writes kingo's
// lines in the terminal and the right-click entries again where they
// changed. Old versions of the agents go (fetch.Get).
func (a *App) updatePrograms(ctx context.Context) error {
	var failed []string
	names := versions.Names
	if f, _, err := a.loadKeys(); err == nil && f.Seal != nil && a.GOOS == "darwin" {
		// Touch ID guards the keys: its plugin now, so that a start offline
		// after a new pin opens them (part 7d)
		names = append(slices.Clone(names), "age-plugin-se")
	}
	for _, name := range names {
		it, err := versions.Item(name, versions.Platform())
		if err == nil && a.DryRun() && !it.Have(a.Places.Programs()) {
			fmt.Fprintf(a.Out, "dry run: kingo-pod would get %s %s\n", versions.Label(name), it.Version)
			continue
		}
		if err == nil {
			_, err = a.program(ctx, name)
		}
		if err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
			failed = append(failed, versions.Label(name))
			continue
		}
		fmt.Fprintf(a.Out, "✓ %s %s is ready.\n", versions.Label(name), it.Version)
	}
	if !a.DryRun() {
		a.refresh()
	}
	if len(failed) > 0 {
		return fmt.Errorf("kingo-pod could not download %s. Check the internet connection, then run kp update again", strings.Join(failed, " and "))
	}
	return nil
}

// refresh writes kingo's lines and the right-click entries as this kingo
// writes them, with the names and entries the student chose in kingo
// setup; before kingo setup there are none to refresh.
func (a *App) refresh() {
	if _, err := os.Stat(a.Places.SettingsFile()); err != nil {
		return
	}
	s, err := settings.Load(a.Places.SettingsFile())
	if err != nil {
		fmt.Fprintf(a.Err, "! %v\n", err)
		return
	}
	a.refreshBlock(s)
	if a.GOOS != "darwin" {
		return
	}
	switch changed, err := a.syncRightClick(s.RightClick); {
	case err != nil:
		fmt.Fprintf(a.Err, "! %v\n", err)
	case changed:
		fmt.Fprintln(a.Out, "✓ kingo-pod updated the right-click entries.")
	}
}

// refreshBlock writes kingo's block again, with the names in it now. A file
// without the block, or with one kingo cannot read, stays as it is:
// kingo setup and kingo status say what to do.
func (a *App) refreshBlock(s settings.Settings) {
	rc, kind, err := shell.RC(a.Getenv("SHELL"), a.Places.Home, a.Getenv("ZDOTDIR"), a.GOOS)
	if err != nil {
		return
	}
	names, found, err := shell.Block(rc)
	if err != nil || !found {
		return
	}
	res, err := a.writeBlock(rc, kind, names, s)
	switch {
	case err != nil:
		fmt.Fprintf(a.Err, "! kingo-pod could not write %s: %v\n", a.short(rc), err)
	case res.Changed:
		fmt.Fprintf(a.Out, "✓ kingo-pod updated its lines in %s. They work in every terminal that you open from now on.\n", a.short(rc))
		if res.Backup != "" {
			fmt.Fprintf(a.Out, "  kingo-pod saved a copy of the old file: %s\n", a.short(res.Backup))
		}
	}
}
