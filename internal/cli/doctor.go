package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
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
		Short: "check everything in detail and say what to do",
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
	fmt.Fprint(a.Out, "kp doctor checks kingo-pod, the sandbox and the agents on this laptop.\n\n")
	lk := a.look(ctx, 10*time.Second, false)
	// the slow ones at once, next to the question to GitHub
	var sandbox, key, disk finding
	var courses, appsF []finding
	var wg sync.WaitGroup
	wg.Go(func() { sandbox = a.sandboxFinding(ctx) })
	wg.Go(func() { courses = a.courseFindings(ctx) })
	wg.Go(func() { appsF = a.appsFindings(ctx, lk) })
	wg.Go(func() { key = a.liveKeyFinding(ctx, lk) })
	wg.Go(func() { disk = a.diskFinding(ctx) })
	wg.Wait()
	lk.wait()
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
	for _, f := range lk.broken {
		show(f)
	}
	show(a.kingoFinding(lk))
	show(a.internetFinding(lk))
	show(a.terminalFinding(lk))
	show(sandbox)
	for _, name := range versions.Names {
		if name != "nono" { // that is the sandbox's line
			show(a.programFinding(name))
		}
	}
	show(a.packagesFinding(ctx))
	show(key)
	for _, f := range slices.Concat(courses, appsF) {
		show(f)
	}
	show(a.roomFinding(lk.laptop))
	show(disk)
	show(a.foldersFinding(lk))
	show(a.rightClickFinding(lk))
	fmt.Fprintln(a.Out)
	switch need {
	case 0:
		fmt.Fprintln(a.Out, a.paint(good, "✓ Everything works."))
	case 1:
		fmt.Fprintln(a.Out, "1 thing needs you. See the line with ! or ✗ above.")
	default:
		fmt.Fprintf(a.Out, "%d things need you. See the lines with ! or ✗ above, and start at the top.\n", need)
	}
	if broken > 0 {
		fmt.Fprintln(a.Out, "Stuck? Run kp status --all and send what it shows to your teacher.")
		return exitCode(1)
	}
	return nil
}

// internetFinding: kingo reached GitHub (where updates come from), and the
// laptop's clock agrees with GitHub's when it answered.
func (a *App) internetFinding(lk *looked) finding {
	err := lk.newestErr
	var invalid x509.CertificateInvalidError
	var unverified *tls.CertificateVerificationError
	switch {
	case err == nil:
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired,
		strings.Contains(err.Error(), "certificate has expired or is not yet valid"):
		return finding{bad, "The laptop's clock seems wrong, because GitHub's certificate looks out of date to it. " + a.clockAdvice()}
	case errors.As(err, &unverified), strings.Contains(err.Error(), "x509:"):
		return finding{warn, fmt.Sprintf("kingo-pod cannot trust its connection to GitHub. The error was: %v. A wrong clock causes this. A network that reads along causes it too, as some campus or hotel networks do. Check the clock first. %s", err, a.clockAdvice())}
	case lk.serverTime.IsZero():
		return finding{warn, fmt.Sprintf("kingo-pod could not reach GitHub, where its updates come from. The error was: %v. Check the internet connection", err)}
	}
	if !lk.serverTime.IsZero() {
		off := lk.answered.Sub(lk.serverTime)
		if off < 0 {
			off = -off
		}
		if off > clockSkew {
			return finding{bad, fmt.Sprintf("The laptop's clock is off by %s. %s", span(off), a.clockAdvice())}
		}
	}
	switch {
	case err != nil:
		return finding{warn, fmt.Sprintf("GitHub answered, but kingo-pod could not read which kingo-pod is the newest. The error was: %v. Try again later. If it stays so, tell your teacher", err)}
	case lk.serverTime.IsZero():
		return finding{good, "kingo-pod can reach where its updates come from"}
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
		return `To set the clock right, open System Settings, then General, then Date & Time, and turn on "Set time and date automatically"`
	case a.WSL:
		return "To set the clock right, close Ubuntu, type wsl --shutdown in PowerShell, then open Ubuntu again"
	}
	return "To set the clock right, run: sudo timedatectl set-ntp true"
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
		return finding{warn, fmt.Sprintf("The sandbox (nono %s) is not there yet. Get it: kp update", it.Version)}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, it.Program(a.Places.Programs()), "setup", "--check-only")
	cmd.Dir = a.Places.Home
	cmd.Env = a.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		why := lastLine(out)
		if why == "" {
			why = err.Error()
		}
		return finding{bad, fmt.Sprintf("The sandbox (nono %s) does not work on this laptop. nono says: %s", it.Version, why)}
	}
	return finding{good, fmt.Sprintf("The sandbox (nono %s) works on this laptop", it.Version)}
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(bytes.ToValidUTF8(out, nil))), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (a *App) packagesFinding(ctx context.Context) finding {
	if pkgs := a.browserNeeds(ctx); len(pkgs) > 0 {
		return finding{warn, lacksPackages(pkgs)}
	}
	return finding{}
}

func (a *App) programFinding(name string) finding {
	it, err := versions.Item(name, versions.Platform())
	if err != nil {
		return finding{bad, err.Error()}
	}
	if !it.Have(a.Places.Programs()) {
		return finding{warn, fmt.Sprintf("%s %s is not there yet. Get it: kp update", versions.Label(name), it.Version)}
	}
	return finding{good, fmt.Sprintf("%s %s", versions.Label(name), it.Version)}
}

// liveKeyFinding asks the provider now about the key kc takes; checkKey
// records the answer, which keyFinding then reads as status does. A key
// that Touch ID guards keeps its last check: doctor asks for no finger
// (kp keys check does).
func (a *App) liveKeyFinding(ctx context.Context, lk *looked) finding {
	k := lk.key
	if k == nil || a.DryRun() || k.IsSealed() { // a dry run checks no key
		return a.keyFinding(lk)
	}
	_, err := a.checkKey(ctx, lk.keys, *k, lk.checks, 10*time.Second)
	lk.checks.Save(a.checksFile())
	switch {
	case errors.Is(err, keys.ErrOffline):
		return finding{warn, fmt.Sprintf("kingo-pod could not reach %s to check your key %q. Check the internet connection", keys.KindName(k.Kind), k.Name)}
	case err != nil && !errors.Is(err, keys.ErrRejected):
		return finding{warn, fmt.Sprintf("kingo-pod could not check your key %q. The error was: %v", k.Name, err)}
	}
	return a.keyFinding(lk)
}

func (a *App) diskFinding(ctx context.Context) finding {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	encrypted, known := a.DiskEncrypted(ctx)
	switch {
	case !known:
		return finding{}
	case !encrypted:
		return finding{warn, "Your disk is not encrypted. Anyone who has your laptop can read your keys. " + keys.DiskAdvice}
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
		return finding{warn, fmt.Sprintf("The folder of %s is gone. If you moved it, start kpc in the new folder. If not, take the project off the list: kp projects", strings.Join(gone, ", "))}
	case n == 1:
		return finding{good, "Your project's folder is there"}
	default:
		return finding{good, fmt.Sprintf("The folders of your %d projects are there", n)}
	}
}
