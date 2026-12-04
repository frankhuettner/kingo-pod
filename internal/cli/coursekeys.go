package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
)

// courseKeysCmd is kp course keys: a teacher's signing keys, one for each
// course. The key stays a random key; kp course keys show gives it as one
// line of text for the password manager, and kp course keys add puts the
// line on another computer (Frank, 4 Dec 2026: "1. ja"). The list is the
// menu; the direct forms serve scripts (Skizze, Runde 29).
func (a *App) courseKeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "your signing keys: see one as a line of text for your password manager, or add one on another computer",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return a.courseKeysMenu() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "show <course>",
		Short: "show the signing key of a course as one line of text, for your password manager",
		Args:  cobra.ExactArgs(1),
		RunE:  func(_ *cobra.Command, args []string) error { return a.courseKeysShow(args[0]) },
	})
	add := &cobra.Command{
		Use:   "add",
		Short: "add a signing key from its line of text, on another computer; kingo-pod asks for the line",
		Long: "Adds a signing key from its line of text, which kp course keys show gave on your other computer.\n" +
			"kingo-pod asks for the line and keeps it hidden on the screen. From a pipe, it reads one line.",
		Args: cobra.NoArgs,
	}
	replace := add.Flags().Bool("replace", false, "replace the signing key this computer has for the course; kingo-pod keeps the old one beside it")
	add.RunE = func(*cobra.Command, []string) error { return a.courseKeysAdd(*replace) }
	cmd.AddCommand(add)
	return cmd
}

// courseKeysShow prints the line on its own on the output, so that
// kp course keys show <course> | pbcopy takes just the line; what it is
// for goes to the screen beside it.
func (a *App) courseKeysShow(name string) error {
	if err := course.CheckName(name); err != nil {
		return usageError{err.Error()}
	}
	path := a.Places.CourseKey(name)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("this computer has no signing key for the course %s. See the keys it has: kp course keys", name)
	}
	key, err := course.LoadKey(path, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Err, "This is your signing key for %s, as one line of text:\n\n", name)
	fmt.Fprintln(a.Out, key.Line())
	fmt.Fprintf(a.Err, "\nCopy the whole line into your password manager.\n")
	fmt.Fprintf(a.Err, "On another computer, run kp course keys add and paste the line there.\n")
	fmt.Fprintf(a.Err, "Don't share the line with others. With it, anyone can make a version of your course that your students accept.\n")
	return nil
}

func (a *App) courseKeysAdd(replace bool) error {
	line, err := a.askSecret("Paste the line with your signing key, then press Enter. The line stays hidden on the screen.")
	if err != nil {
		return err
	}
	if line == "" {
		return errors.New("kingo-pod got no line. Nothing changed")
	}
	key, err := course.ParseLine(line)
	if err != nil {
		return fmt.Errorf("%w. Nothing changed", err)
	}
	path := a.Places.CourseKey(key.Course)
	fp := course.Fingerprint(key.Public)
	if _, err := os.Lstat(path); err == nil {
		have, err := course.LoadKey(path, key.Course)
		if err == nil && course.Fingerprint(have.Public) == fp {
			fmt.Fprintf(a.Out, "✓ This computer has your signing key for %s already, with the fingerprint %s. Nothing changed.\n", key.Course, fp)
			return nil
		}
		what := "a signing key for " + key.Course + " that kingo-pod cannot read"
		if err == nil {
			what = fmt.Sprintf("another signing key for %s, with the fingerprint %s", key.Course, course.Fingerprint(have.Public))
		}
		if !replace {
			if !a.interactive() {
				return fmt.Errorf("this computer has %s. The line holds the key with the fingerprint %s. Nothing changed. To put the key from the line in its place, run: kp course keys add --replace", what, fp)
			}
			yes, err := a.confirmWith(fmt.Sprintf("This computer has %s. Put the key from the line, with the fingerprint %s, in its place?", what, fp),
				"kingo-pod keeps the old key in a file beside it.")
			if err != nil {
				return err
			}
			if !yes {
				fmt.Fprintln(a.Out, "Nothing changed.")
				return nil
			}
		}
		aside, err := course.SetAside(path, a.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "✓ kingo-pod keeps the old key in %s.\n", a.short(aside))
	}
	if err := course.SaveKey(path, key, a.Now()); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod added your signing key for %s: %s\n", key.Course, a.short(path))
	fmt.Fprintf(a.Out, "  Its fingerprint is %s. It is the same fingerprint that kp course build showed on your other computer.\n", fp)
	fmt.Fprintf(a.Out, "  You can now build new versions of %s on this computer.\n", key.Course)
	return nil
}

// courseKeysMenu lists the signing keys; in a terminal, the list is the
// menu.
func (a *App) courseKeysMenu() error {
	names, err := course.KeyCourses(a.Places.CourseKeys())
	if err != nil {
		return err
	}
	if !a.interactive() {
		a.writeCourseKeys(a.Out, names)
		return nil
	}
	var list []choice
	for _, name := range names {
		list = append(list, choice{fmt.Sprintf("%-28s %s", name, a.courseKeyLine(name)), name})
	}
	list = append(list, choice{"+ Add a signing key from another computer", "+"})
	picked, err := a.choose("Your signing keys  (↑ ↓ Enter, Esc to leave)", list)
	if err != nil {
		return err
	}
	if picked == "+" {
		return a.courseKeysAdd(false)
	}
	yes, err := a.confirmWith(fmt.Sprintf("Show your signing key for %s as one line of text?", picked),
		"Make sure that nobody else sees your screen. Then copy the line into your password manager.")
	if err != nil {
		return err
	}
	if !yes {
		fmt.Fprintln(a.Out, "kingo-pod did not show the key.")
		return nil
	}
	return a.courseKeysShow(picked)
}

func (a *App) writeCourseKeys(w io.Writer, names []string) {
	if len(names) == 0 {
		fmt.Fprintln(w, "This computer has no signing keys yet. kp course new makes one, together with a new course.")
	} else {
		fmt.Fprintf(w, "kingo-pod keeps your signing keys in %s:\n", a.short(a.Places.CourseKeys()))
		for _, name := range names {
			fmt.Fprintf(w, "  %-28s %s\n", name, a.courseKeyLine(name))
		}
		fmt.Fprintln(w, "To see a key as one line of text for your password manager, run: kp course keys show <course>")
	}
	fmt.Fprintln(w, "To add a key from another computer, run: kp course keys add")
}

// courseKeyLine is what the list says of the key: its fingerprint.
func (a *App) courseKeyLine(name string) string {
	key, err := course.LoadKey(a.Places.CourseKey(name), name)
	if err != nil {
		return "kingo-pod cannot read this key"
	}
	return "fingerprint " + course.Fingerprint(key.Public)
}
