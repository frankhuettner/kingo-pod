package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/fetch"
	"github.com/frankhuettner/kingo-pod/v2/internal/rightclick"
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
// on this laptop only (KINGO_UPDATE_FROM=file://… or http://127.0.0.1:…).
func (a *App) updateSource() string {
	if v := a.Getenv("KINGO_UPDATE_FROM"); local(v) {
		return v
	}
	return update.Source
}

// installFrom is where the programs of a release are; as in install.sh,
// KINGO_INSTALL_FROM names the CI's own build (here: on this laptop only).
func (a *App) installFrom() string {
	if v := a.Getenv("KINGO_INSTALL_FROM"); local(v) {
		return v
	}
	return ""
}

func local(v string) bool {
	return strings.HasPrefix(v, "file:///") || strings.HasPrefix(v, "http://127.0.0.1:")
}

func (a *App) updateCmd() *cobra.Command {
	var programs bool
	cmd := &cobra.Command{
		Use:         "update",
		Short:       "get the newest kingo and the agents it works with",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !programs {
				done, err := a.updateSelf(c.Context())
				if err != nil {
					return err
				}
				if done {
					// the new kingo knows its own agents
					return a.Restart(a.Places.Program(), []string{"kingo", "update", "--programs"})
				}
			}
			return a.updatePrograms(c.Context())
		},
	}
	cmd.Flags().BoolVar(&programs, "programs", false, "only the agents and kingo's lines (the new kingo runs this)")
	cmd.Flags().MarkHidden("programs")
	return cmd
}

// updateSelf puts the newest kingo in place of this one; done means it did.
func (a *App) updateSelf(ctx context.Context) (done bool, err error) {
	v := version.Version
	if !version.Valid(v) {
		fmt.Fprintf(a.Out, "This kingo is a build of its own (%s), so kingo update leaves it as it is.\n", v)
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ask, cancelAsk := context.WithTimeout(ctx, 20*time.Second)
	r, _, err := update.Newest(ask, a.HTTP, a.updateSource())
	cancelAsk()
	if err != nil {
		return false, fmt.Errorf("kingo could not find out which kingo is the newest (%v). Check the internet connection, then try again", err)
	}
	c, err := version.Compare(r.Version, v)
	if err != nil {
		return false, err
	}
	if c <= 0 {
		fmt.Fprintf(a.Out, "✓ kingo %s is the newest.\n", v)
		return false, nil
	}
	dest := a.Places.Program()
	if _, err := os.Stat(dest); err != nil {
		return false, fmt.Errorf("kingo %s is out, but there is no kingo in %s to replace. Install it with the line from your teacher", r.Version, a.short(a.Places.Bin))
	}
	platform := versions.Platform()
	src := update.From(a.installFrom(), r.Version) + "/kingo-" + platform
	if a.DryRun() {
		fmt.Fprintf(a.Out, "dry run: kingo would put kingo %s from %s in place of %s (%s)\n", r.Version, src, a.short(dest), v)
		return false, nil
	}
	fmt.Fprintf(a.Out, "Getting kingo %s …\n", r.Version)
	if err := update.Replace(ctx, a.HTTP, src, r.SHA256[platform], dest); err != nil {
		return false, fmt.Errorf("kingo stayed at %s: %w", v, err)
	}
	a.Log.Info("updated", "from", v, "to", r.Version)
	fmt.Fprintf(a.Out, "✓ kingo %s, in place of %s.\n", r.Version, v)
	return true, nil
}

// updatePrograms gets the agents this kingo works with, and writes kingo's
// lines in the terminal and the right-click entries again where they
// changed. Old versions of the agents go (fetch.Get).
func (a *App) updatePrograms(ctx context.Context) error {
	var failed []string
	for _, name := range []string{"nono", "claude", "opencode"} {
		it, err := versions.Item(name, versions.Platform())
		if err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
			failed = append(failed, label(name))
			continue
		}
		if it.Have(a.Places.Programs()) {
			fmt.Fprintf(a.Out, "✓ %s %s\n", label(name), it.Version)
			continue
		}
		if a.DryRun() {
			fmt.Fprintf(a.Out, "dry run: kingo would get %s %s\n", label(name), it.Version)
			continue
		}
		fmt.Fprintf(a.Out, "Getting %s %s …\n", label(name), it.Version)
		get, cancel := context.WithTimeout(ctx, 20*time.Minute)
		_, err = fetch.Get(get, a.HTTP, it, a.Places.Programs(), a.Places.Cache)
		cancel()
		if err != nil {
			fmt.Fprintf(a.Err, "! %v\n", err)
			failed = append(failed, label(name))
			continue
		}
		fmt.Fprintf(a.Out, "✓ %s %s\n", label(name), it.Version)
	}
	if !a.DryRun() {
		a.refresh()
	}
	if len(failed) > 0 {
		return fmt.Errorf("kingo could not get %s. Check the internet connection, then: kingo update", strings.Join(failed, " and "))
	}
	return nil
}

// refresh writes kingo's lines and the right-click entries as this kingo
// writes them, with the names the student chose before; it adds nothing.
func (a *App) refresh() {
	s, err := settings.Load(a.Places.SettingsFile())
	if err != nil {
		fmt.Fprintf(a.Err, "! %v\n", err)
		return
	}
	if rc, kind, err := shell.RC(a.Getenv("SHELL"), a.Places.Home, a.Getenv("ZDOTDIR"), a.GOOS); err == nil {
		if names, err := shell.Have(rc); err == nil && len(names) > 0 {
			res, err := shell.Write(rc, shell.Body(kind, a.Places.Program(), names, s.TabCompletion), a.Now())
			switch {
			case err != nil:
				fmt.Fprintf(a.Err, "! kingo could not write %s: %v\n", a.short(rc), err)
			case res.Changed:
				fmt.Fprintf(a.Out, "✓ kingo's lines in %s are new; they work in a new terminal.\n", a.short(rc))
				if res.Backup != "" {
					fmt.Fprintf(a.Out, "  The file as it was before: %s\n", a.short(res.Backup))
				}
			}
		}
	}
	if a.GOOS != "darwin" {
		return
	}
	mine, err := rightclick.Mine(a.Places.Home)
	if err != nil || len(mine) == 0 {
		return // none, or the student took them away
	}
	made, removed, err := rightclick.Write(a.Places.Home, a.Places.Program(), s.RightClick)
	switch {
	case err != nil:
		fmt.Fprintf(a.Err, "! %v\n", err)
	case len(made)+len(removed) > 0:
		a.Command(pbs, "-update")
		fmt.Fprintln(a.Out, "✓ The right-click entries are new.")
	}
}
