package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/versions"
)

// kingo doctor checks and says what to do (Skizze, Runde 30: "doctor
// bleibt eigen, prüft und schlägt Lösung vor"). In step 2 the part of the
// agents: kingo, the terminal, the sandbox, the agents, the key, the
// internet and the clock, room, the disk, the projects, the right-click.
// It changes nothing but the record of the key's check.

func (a *App) doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "check kingo, the sandbox, the agents and your key, and say what to do",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return a.doctor(c.Context())
		},
	}
}

// clockSkew is how far the laptop's clock may be off; more, and logins
// and downloads fail with errors about certificates.
const clockSkew = 5 * time.Minute

func (a *App) doctor(ctx context.Context) error {
	fmt.Fprint(a.Out, "kingo doctor checks kingo, the sandbox and the agents on this laptop.\n\n")
	lk, err := a.look(ctx, 10*time.Second)
	if err != nil {
		return err
	}
	var need, broken int
	show := func(f finding) {
		if f.text == "" {
			return
		}
		switch f.sign {
		case warn:
			need++
		case bad:
			need++
			broken++
		}
		fmt.Fprintf(a.Out, "%s %s\n", a.paint(f.sign, f.sign.String()), f.text)
	}
	show(a.kingoFinding(lk))
	show(a.internetFinding(lk))
	show(a.terminalFinding(lk))
	show(a.sandboxFinding(ctx))
	show(a.programFinding("claude"))
	show(a.programFinding("opencode"))
	show(a.liveKeyFinding(ctx, lk))
	show(a.roomFinding(lk.laptop))
	show(a.diskFinding(ctx))
	show(a.foldersFinding(lk))
	show(a.rightClickFinding(lk))
	fmt.Fprintln(a.Out)
	switch need {
	case 0:
		fmt.Fprintln(a.Out, a.paint(good, "✓ Everything works."))
	case 1:
		fmt.Fprintln(a.Out, "1 thing needs you: see the line with ! or ✗ above.")
	default:
		fmt.Fprintf(a.Out, "%d things need you: see the lines with ! or ✗ above, from the top.\n", need)
	}
	if broken > 0 {
		fmt.Fprintln(a.Out, "Stuck? Send your teacher: kingo status --all")
		return exitCode(1)
	}
	return nil
}

// internetFinding: kingo reached GitHub (where updates come from), and the
// laptop's clock agrees with GitHub's.
func (a *App) internetFinding(lk *looked) finding {
	if err := lk.newestErr; err != nil {
		if strings.Contains(err.Error(), "certificate has expired or is not yet valid") {
			return finding{bad, "The laptop's clock seems wrong: the internet's certificates look invalid to it. " + a.clockAdvice()}
		}
		return finding{warn, fmt.Sprintf("kingo could not reach GitHub, where updates come from (%v). Check the internet connection", err)}
	}
	if lk.serverTime.IsZero() {
		return finding{good, "kingo can reach where its updates come from"}
	}
	off := time.Since(lk.serverTime)
	if off < 0 {
		off = -off
	}
	if off > clockSkew {
		return finding{bad, fmt.Sprintf("The laptop's clock is off by %s. %s", span(off), a.clockAdvice())}
	}
	return finding{good, "The internet works, and the laptop's clock is right"}
}

// span says a time span in words: "12 minutes", "3 hours", "2 days".
func span(d time.Duration) string {
	n, unit := int(d.Round(time.Minute)/time.Minute), "minute"
	switch {
	case d >= 48*time.Hour:
		n, unit = int(d.Round(time.Hour)/(24*time.Hour)), "day"
	case d >= 2*time.Hour:
		n, unit = int(d.Round(time.Hour)/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func (a *App) clockAdvice() string {
	switch {
	case a.GOOS == "darwin":
		return `Set it right: System Settings, General, Date & Time, then turn on "Set time and date automatically"`
	case a.WSL:
		return "Set it right: close Ubuntu, type wsl --shutdown in PowerShell, then open Ubuntu again"
	}
	return "Set it right: sudo timedatectl set-ntp true"
}

// sandboxFinding asks nono whether its sandbox works on this laptop
// (`nono setup --check-only`: "Only verify installation and sandbox
// support, don't create files").
func (a *App) sandboxFinding(ctx context.Context) finding {
	it, err := versions.Item("nono", versions.Platform())
	if err != nil {
		return finding{bad, err.Error()}
	}
	if !it.Have(a.Places.Programs()) {
		return finding{warn, fmt.Sprintf("The sandbox (nono %s) is not there yet. Get it: kingo update", it.Version)}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, it.Program(a.Places.Programs()), "setup", "--check-only")
	cmd.Dir = a.Places.Home
	if a.Environ != nil {
		cmd.Env = a.Environ()
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		why := lastLine(out)
		if why == "" {
			why = err.Error()
		}
		return finding{bad, fmt.Sprintf("The sandbox (nono %s) does not work on this laptop: %s", it.Version, why)}
	}
	return finding{good, fmt.Sprintf("The sandbox (nono %s) works on this laptop", it.Version)}
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(bytes.ToValidUTF8(out, nil))), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (a *App) programFinding(name string) finding {
	it, err := versions.Item(name, versions.Platform())
	if err != nil {
		return finding{bad, err.Error()}
	}
	if !it.Have(a.Places.Programs()) {
		return finding{warn, fmt.Sprintf("%s %s is not there yet. Get it: kingo update", label(name), it.Version)}
	}
	return finding{good, fmt.Sprintf("%s %s", label(name), it.Version)}
}

// liveKeyFinding asks OpenRouter now about the key kc would take.
func (a *App) liveKeyFinding(ctx context.Context, lk *looked) finding {
	k := keyOf(lk.keys, lk.p)
	if k == nil {
		return a.keyFinding(lk.keys, lk.checks, lk.p)
	}
	credit, err := a.checkKey(ctx, *k, lk.checks, 10*time.Second)
	lk.checks.Save(a.checksFile())
	switch {
	case errors.Is(err, keys.ErrRejected):
		return finding{bad, fmt.Sprintf("OpenRouter does not accept your key %q any more. Replace it: kingo keys add %q --replace", k.Name, k.Name)}
	case errors.Is(err, keys.ErrOffline):
		return finding{warn, fmt.Sprintf("kingo could not reach OpenRouter to check your key %q. Check the internet connection", k.Name)}
	case err != nil:
		return finding{warn, fmt.Sprintf("kingo could not check your key %q: %v", k.Name, err)}
	case credit.Low():
		return finding{warn, fmt.Sprintf("Your key %q is nearly used up: %s. %s", k.Name, credit, refill(credit))}
	}
	return finding{good, fmt.Sprintf("Your key %q works: %s", k.Name, credit)}
}

func (a *App) diskFinding(ctx context.Context) finding {
	if a.DiskEncrypted == nil {
		return finding{}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	encrypted, known := a.DiskEncrypted(ctx)
	switch {
	case !known:
		return finding{}
	case !encrypted:
		return finding{warn, "Your disk is not encrypted: anyone with your laptop can read your keys. " + keys.DiskAdvice}
	}
	return finding{good, "Your disk is encrypted"}
}

func (a *App) foldersFinding(lk *looked) finding {
	var gone []string
	for _, p := range lk.projects.Projects {
		if !isDir(p.Dir) {
			gone = append(gone, fmt.Sprintf("%s (%s)", p.Name, a.short(p.Dir)))
		}
	}
	switch n := len(lk.projects.Projects); {
	case n == 0:
		return finding{}
	case len(gone) > 0:
		return finding{warn, fmt.Sprintf("The folder of %s is gone. Moved it? Then start kc in the new folder. Else take the project off the list: kingo projects", strings.Join(gone, ", "))}
	case n == 1:
		return finding{good, "Your project's folder is there"}
	default:
		return finding{good, fmt.Sprintf("The folders of your %d projects are there", n)}
	}
}
