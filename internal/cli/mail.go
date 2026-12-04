package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
)

// kp mail: the account of the course's mail service (plan of step 6, part
// 6g). kingo-pod talks to the service in its container (mailctl), which the
// agent cannot: it has no Podman. A menu in a terminal; the direct forms
// for workbooks.
func (a *App) mailCmd() *cobra.Command {
	var address string
	var own bool
	cmd := &cobra.Command{
		Use:   "mail [setup | status | case | organize | drafts | forget]",
		Short: "the mailbox of your course's mail service",
		Long: "The mailbox of the mail service of your course. In a terminal, kp mail shows a\n" +
			"menu. The direct forms:\n" +
			"  kp mail setup           set up the account: its address and app password\n" +
			"  kp mail status          the account, its folders and the last sync\n" +
			"  kp mail case            load the course's mails into a course's mailbox\n" +
			"  kp mail organize on     let workflows mark, star, label and archive mails\n" +
			"                          in your own mailbox (off: they wait)\n" +
			"  kp mail drafts on       let workflows put drafts into your own mailbox\n" +
			"  kp mail forget          forget the account here; the mailbox stays\n" +
			"kingo-pod never sends from your own mailbox. From a course's mailbox it sends\n" +
			"what you approved in n8n, and only to your own address.",
		Args:        cobra.MaximumNArgs(2),
		Annotations: map[string]string{levelKey: Student},
		RunE: func(c *cobra.Command, args []string) error {
			return a.mail(c.Context(), args, address, own)
		},
	}
	cmd.Flags().StringVar(&address, "address", "", "the mailbox's address, for kp mail setup")
	cmd.Flags().BoolVar(&own, "own", false, "kp mail setup: your own mailbox, not a course's")
	return cmd
}

// mail does what kp mail's args say; none: the menu, or without a
// terminal the status.
func (a *App) mail(ctx context.Context, args []string, address string, own bool) error {
	c, err := a.appsCourse("")
	if err != nil {
		return err
	}
	if !c.Runs("mail") {
		return fmt.Errorf("the course %s has no mail service", c.Name)
	}
	m, err := a.courseManager(c, false)
	if err != nil {
		return err
	}
	running, err := m.Running(ctx, c)
	if err != nil {
		return err
	}
	if !running["mail"] {
		return errors.New("the mail service is not running. Start the apps first: kp up")
	}
	what := ""
	if len(args) > 0 {
		what = args[0]
	}
	if what == "" {
		if !a.interactive() {
			what = "status"
		} else if what, err = a.mailMenu(ctx, m, c); err != nil || what == "" {
			return err
		}
	}
	state := ""
	if len(args) > 1 {
		state = args[1]
	}
	switch what {
	case "setup":
		return a.mailSetup(ctx, m, c, address, own)
	case "status":
		return a.mailctl(ctx, m, c, false, "status")
	case "case":
		return a.mailctl(ctx, m, c, false, "seed")
	case "organize", "drafts":
		return a.mailSwitch(ctx, m, c, what, state)
	case "forget":
		return a.mailForget(ctx, m, c)
	}
	return usageError{fmt.Sprintf("kp mail takes setup, status, case, organize on|off, drafts on|off or forget, not %q", what)}
}

// mailMenu asks what to do with the mailbox, as it is now.
func (a *App) mailMenu(ctx context.Context, m *apps.Manager, c apps.Course) (string, error) {
	s, err := m.Mail(ctx, c)
	if err != nil {
		return "", err
	}
	var list []choice
	switch {
	case s.Address == "":
		list = append(list, choice{"Set up the account", "setup"})
	case s.Own:
		list = append(list, choice{"Status", "status"},
			choice{fmt.Sprintf("%-26s %s", "Changes by workflows", onOff(s.Organize)), "organize"},
			choice{fmt.Sprintf("%-26s %s", "Drafts by workflows", onOff(s.Drafts)), "drafts"},
			choice{"Forget the account", "forget"})
	default:
		list = append(list, choice{"Status", "status"}, choice{"Load the course's mails", "case"},
			choice{"Set up the account again", "setup"}, choice{"Forget the account", "forget"})
	}
	title := "The mailbox of " + c.Name + "  (↑ ↓ Enter, Esc to leave)"
	if s.Address != "" {
		kind := "a mailbox made for the course"
		if s.Own {
			kind = "your own mailbox"
		}
		title = fmt.Sprintf("%s, %s  (↑ ↓ Enter, Esc to leave)", s.Address, kind)
	}
	picked, err := a.choose(title, list)
	if err != nil {
		return "", err
	}
	if picked == "organize" || picked == "drafts" {
		on := map[string]bool{"organize": s.Organize, "drafts": s.Drafts}[picked]
		return picked + map[bool]string{true: " off", false: " on"}[on], nil
	}
	return picked, nil
}

func onOff(on bool) string { return map[bool]string{true: "on", false: "off"}[on] }

// mailSetup sets the account up: mailctl asks for the address and the app
// password (hidden) in a terminal; without one it reads the password from
// the input, so that a workbook can pipe it, never from the command line.
func (a *App) mailSetup(ctx context.Context, m *apps.Manager, c apps.Course, address string, own bool) error {
	if a.interactive() && !own {
		kind, err := a.choose("Which mailbox?  (↑ ↓ Enter, Esc to leave)", []choice{
			{"A mailbox made for the course   kingo-pod sends what you approve in n8n, only to your own address", "course"},
			{"Your own mailbox                kingo-pod never sends from it; you turn on what workflows may change", "own"},
		})
		if err != nil {
			return err
		}
		own = kind == "own"
	}
	args := []string{"config"}
	if address != "" {
		args = append(args, "--address", address)
	}
	if own {
		args = append(args, "--own")
	}
	if !a.interactive() {
		if address == "" {
			return usageError{"without a terminal, kp mail setup needs --address, and the app password on its input"}
		}
		args = append(args, "--password-stdin", "--yes")
	}
	if err := a.mailctl(ctx, m, c, true, args...); err != nil {
		return err
	}
	return m.MailRights(ctx, c)
}

// mailSwitch turns a switch of an own mailbox on, after the person typed
// yes, or off.
func (a *App) mailSwitch(ctx context.Context, m *apps.Manager, c apps.Course, which, state string) error {
	if state != "on" && state != "off" {
		return usageError{fmt.Sprintf("kp mail %s takes on or off", which)}
	}
	if state == "on" {
		what := map[string]string{
			"organize": "Workflows may then mark, star, label and archive the mails of your own mailbox. Nothing deletes a mail.",
			"drafts":   "Workflows may then put drafts into your own mailbox. kingo-pod still never sends from it.",
		}[which]
		typed, err := a.typedYes(what + " Type yes to turn it on.")
		if err != nil {
			return err
		}
		if typed != "yes" {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	return a.mailctl(ctx, m, c, false, "switch", which, state)
}

// mailForget forgets the account here, after the person typed yes: the
// service's volume goes, then kp up makes it anew.
func (a *App) mailForget(ctx context.Context, m *apps.Manager, c apps.Course) error {
	typed, err := a.typedYes("kingo-pod forgets the account here: its address, its app password and the copy of its mails on this laptop. The mailbox at the provider stays as it is. Type yes to forget it.")
	if err != nil {
		return err
	}
	if typed != "yes" {
		fmt.Fprintln(a.Out, "Nothing changed.")
		return nil
	}
	if err := m.ForgetMail(ctx, c); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "✓ kingo-pod forgot the account. Set one up again with: kp mail setup")
	return nil
}

// typedYes asks the person to type yes: in a terminal, else one line of
// the input (a workbook pipes it).
func (a *App) typedYes(title string) (string, error) {
	if a.interactive() {
		typed, _, err := typedName(a, title, "Enter changes nothing")
		return typed, err
	}
	line, err := a.lines().ReadString('\n')
	if err != nil && line == "" {
		return "", nil
	}
	return strings.TrimSpace(line), nil
}

// mailctl runs mailctl in the mail service's container with the person's
// input and output; asks: it may ask, so a terminal's goes along.
func (a *App) mailctl(ctx context.Context, m *apps.Manager, c apps.Course, asks bool, args ...string) error {
	var in io.Reader
	if asks {
		in = a.In
		if !a.interactive() {
			in = a.lines()
		}
	}
	return m.MailCtl(ctx, c, asks && a.interactive(), in, a.Out, a.Err, args...)
}
