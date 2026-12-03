package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// courseCmd is for teachers: a course folder becomes one signed file for
// the students (Skizze, "Kurs machen"; plan of step 3). Each part of the
// build adds its command here.
func (a *App) courseCmd() *cobra.Command {
	c := &cobra.Command{
		Use:         "course",
		Short:       "make a course for your students: kingo course new <folder>",
		Annotations: map[string]string{levelKey: Teacher},
		Args:        cobra.NoArgs,
		RunE:        func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	c.AddCommand(&cobra.Command{
		Use:   "new <folder>",
		Short: "make a course folder, with an example in each part, and your signing key",
		Long: "Makes a course folder, with an example in each part, and your signing key.\n" +
			"The name of the folder is the name of the course, for example ~/courses/abp-fmba-2027.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error { return a.courseNew(args[0]) },
	})
	build := &cobra.Command{
		Use:   "build [<folder>]",
		Short: "make the signed file for your students: <course>.kingo",
		Long: "Makes <course>.kingo in the course folder: the course in one file, signed with your key.\n" +
			"Upload it to your website, always to the same address.\n" +
			"Without a folder, kingo builds the course you are in.",
		Args: cobra.MaximumNArgs(1),
	}
	password := build.Flags().Bool("password", false, "lock the course with a password, or give it a new one")
	build.RunE = func(_ *cobra.Command, args []string) error { return a.courseBuild(args, *password) }
	preview := &cobra.Command{
		Use:   "preview [<folder>]",
		Short: "see the course as your students will, in a preview project: ~/kingo-preview/<course>",
		Long: "Puts the course, as it is in its folder, into a preview project, as your students' kingo will:\n" +
			"the first time like an install, after that like an update, with the same message.\n" +
			"It needs no file, and your students see nothing of it.\n" +
			"Without a folder, kingo takes the course you are in.",
		Args: cobra.MaximumNArgs(1),
	}
	fresh := preview.Flags().Bool("fresh", false, "make the preview project anew, as a new student gets it")
	preview.RunE = func(_ *cobra.Command, args []string) error { return a.coursePreview(args, *fresh) }
	c.AddCommand(preview, build)
	return c
}

func (a *App) courseNew(want string) error {
	if strings.HasPrefix(want, "-") {
		return usageError{fmt.Sprintf("%s is not a folder. Name a folder, for example ~/courses/abp-fmba-2027", want)}
	}
	dir := a.full(want)
	name := filepath.Base(dir)
	if err := course.CheckName(name); err != nil {
		return err
	}
	// A key made before stays, and must be readable before kingo makes the folder.
	keyPath := a.Places.CourseKey(name)
	if _, err := os.Lstat(keyPath); err == nil {
		if _, err := course.LoadKey(keyPath, name); err != nil {
			return err
		}
	}
	if err := course.New(dir, a.Now().Year()); err != nil {
		return err
	}
	key, made, err := course.NewKey(keyPath, name, a.Now())
	if err != nil {
		return fmt.Errorf("kingo made the course folder, but not your signing key: %w", err)
	}

	fmt.Fprintf(a.Out, "✓ kingo made the course %s in %s:\n", name, a.short(dir))
	for _, row := range [][2]string{
		{course.SpecFile, "title, version, changes, keys"},
		{"course-material/", "what your students read and use"},
		{"ai-briefing/", "what the AI should know about the course"},
		{"ai-skills/", "skills for the AI"},
	} {
		fmt.Fprintf(a.Out, "  %-19s %s\n", row[0], row[1])
	}
	fmt.Fprintln(a.Out)
	if made {
		a.sayNewKey(name, keyPath)
	} else {
		fmt.Fprintf(a.Out, "✓ kingo keeps your signing key for %s: %s\n", name, a.short(keyPath))
		fmt.Fprintln(a.Out, "  So students who installed the course get your new versions too.")
	}
	fmt.Fprintf(a.Out, "  Fingerprint: %s\n\n", course.Fingerprint(key.Public))
	fmt.Fprintf(a.Out, "Next: open %s and fill the folders.\n", filepath.Join(a.short(dir), course.SpecFile))
	return nil
}

func (a *App) sayNewKey(name, keyPath string) {
	fmt.Fprintf(a.Out, "✓ Your signing key for %s: %s\n", name, a.short(keyPath))
	fmt.Fprintln(a.Out, "  Keep a copy in a safe place, such as your password manager. Without it,")
	fmt.Fprintln(a.Out, "  no new version reaches the students who installed the course.")
}

// courseBuild makes <course>.kingo in the course folder (plan of step 3,
// 3b): it shows what is new since the last file and asks, signs with the
// teacher's key, and with --password, or if the last file had one,
// encrypts. .kingo-built remembers the file for the next build.
func (a *App) courseBuild(args []string, newPassword bool) error {
	dir, err := a.courseDir(args)
	if err != nil {
		return err
	}
	c, err := course.Collect(dir)
	if err != nil {
		return err
	}
	last, err := course.LoadBuilt(dir)
	if err != nil {
		return err
	}
	if last != nil {
		if err := last.CheckVersion(c.Spec.Version); err != nil {
			return err
		}
	}
	keyPath := a.Places.CourseKey(c.Name)
	var key *course.Key
	if _, err := os.Lstat(keyPath); err == nil || last != nil {
		if key, err = a.buildKey(c.Name, keyPath, last); err != nil {
			return err
		}
	}

	a.showBuild(c, last)
	if a.interactive() {
		yes, err := a.confirmWith(fmt.Sprintf("Build %s.kingo?", c.Name), "kingo signs it with your key; then you upload it.")
		if err != nil {
			return err
		}
		if !yes {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	password, check, err := a.buildPassword(c.Name, last, newPassword)
	if err != nil {
		return err
	}
	made := false
	if key == nil { // the first file, and no key yet
		if key, made, err = course.NewKey(keyPath, c.Name, a.Now()); err != nil {
			return err
		}
	}
	out := filepath.Join(dir, c.Name+".kingo")
	head, err := c.Pack(out, key, password)
	if err != nil {
		return err
	}
	err = course.WriteBuilt(dir, &course.Built{
		Version: c.Spec.Version, Changes: c.Spec.Changes, When: a.Now().UTC().Truncate(time.Second),
		Public: head.Public, Encrypted: head.Encrypted, PasswordCheck: check, Files: c.Files,
	})
	if err != nil {
		return fmt.Errorf("kingo built %s, but cannot note it in %s: %w", a.short(out), course.BuiltFile, err)
	}

	lock := "without a password"
	if head.Encrypted {
		lock = "with a password"
	}
	fmt.Fprintf(a.Out, "✓ kingo built %s.kingo: version %s, %d files, %s, %s.\n",
		c.Name, head.Version, len(c.Files), fileSize(head.Size), lock)
	fmt.Fprintf(a.Out, "  In %s. Signed with your key, fingerprint %s.\n", a.short(dir), course.Fingerprint(key.Public))
	fmt.Fprintln(a.Out, "  kingo opened it as your students' kingo will: it is good.")
	if version.Pre(version.Version) {
		// a student on a release does not get a pre-release (step 5, part 5b)
		fmt.Fprintf(a.Err, "! This kingo, %s, is not a release yet. If the course uses something new in it, students who have a release of kingo can take it only once that comes out.\n", version.Version)
	}
	if made {
		fmt.Fprintln(a.Out)
		a.sayNewKey(c.Name, keyPath)
	}
	fmt.Fprintf(a.Out, "\nNext: upload %s.kingo to your website, always to the same address.\n", c.Name)
	a.sayListEntry(c.Name, c.Spec.Title, head.Public)
	return nil
}

// sayListEntry says how the course name gets into the list of courses, so
// that students install it by its name; or, when the list has it with
// another key, that they would not take this file (step 5, part 5c).
func (a *App) sayListEntry(name, title, public string) {
	// a short wait: the course is built, and a build may be offline
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	l, err := a.courseList(ctx)
	if err != nil {
		return // no list now: the next build says it
	}
	switch in := l.Find(name); {
	case in == nil:
		entry := course.Entry(name, title, "https://<where you upload it>/"+name+".kingo", public)
		fmt.Fprintf(a.Out, "\nTo list it, so that your students can install it by its name (kingo install %s), send these lines\nto the keeper of the list of courses on huettner.io, with the address of your file:\n\n%s", name, entry)
	case in.Key != public:
		fmt.Fprintf(a.Err, "! The list of courses has %s with another key (%s), so students who install it by its name do not take this file.\n"+
			"  Name your course another way, or send your new key to the keeper of the list.\n", name, course.FingerprintOf(in.Key))
	}
}

// courseDir is the course folder build works on: the one named, else the
// one kingo was started in, or above it.
func (a *App) courseDir(args []string) (string, error) {
	if len(args) == 1 {
		if strings.HasPrefix(args[0], "-") {
			return "", usageError{fmt.Sprintf("%s is not a folder. Name the course folder, for example ~/courses/abp-fmba-2027", args[0])}
		}
		return a.full(args[0]), nil
	}
	start := a.cwd()
	for dir := start; ; dir = filepath.Dir(dir) {
		if fi, err := os.Lstat(filepath.Join(dir, course.SpecFile)); err == nil && fi.Mode().IsRegular() {
			return dir, nil
		}
		if dir == a.Places.Home || dir == filepath.Dir(dir) {
			return "", fmt.Errorf("kingo found no course in %s: no %s there or above. Name the course folder, for example: kingo course build ~/courses/abp-fmba-2027",
				a.short(start), course.SpecFile)
		}
	}
}

// buildKey is the teacher's signing key; after a first file, the one that
// signed it, else no student's kingo takes the new file.
func (a *App) buildKey(name, keyPath string, last *course.Built) (*course.Key, error) {
	key, err := course.LoadKey(keyPath, name)
	switch {
	case err != nil && last != nil:
		return nil, fmt.Errorf("%w. The last file of %s was signed with the key %s: the next one must be too, or your students' kingo does not take it",
			err, name, course.FingerprintOf(last.Public))
	case err != nil:
		return nil, err
	case last != nil && course.FingerprintOf(last.Public) != course.Fingerprint(key.Public):
		return nil, fmt.Errorf("your signing key for %s (%s) is not the one that signed the last file (%s), so your students' kingo would not take the new file. Put a copy of that key at %s",
			name, course.Fingerprint(key.Public), course.FingerprintOf(last.Public), a.short(keyPath))
	}
	return key, nil
}

// showBuild lists what goes into the file: what changed since the last
// one, or, for the first, each file; and what stays out.
func (a *App) showBuild(c *course.Contents, last *course.Built) {
	added, changed, gone := c.Since(last)
	if last == nil {
		fmt.Fprintf(a.Out, "%s %s, the first file, with %d files:\n", c.Name, c.Spec.Version, len(c.Files))
	} else {
		fmt.Fprintf(a.Out, "%s %s; the last file was %s (%s):\n", c.Name, c.Spec.Version, last.Version, when(last.When, a.Now()))
	}
	for _, g := range []struct {
		label string
		names []string
	}{{"New", added}, {"Changed", changed}, {"Gone", gone}} {
		label := fmt.Sprintf("%-8s ", g.label)
		if last == nil { // the first file: each file, without a label
			label = ""
		}
		for i, name := range g.names {
			if i == 20 {
				fmt.Fprintf(a.Out, "  %s… and %d more\n", strings.Repeat(" ", len(label)), len(g.names)-i)
				break
			}
			fmt.Fprintf(a.Out, "  %s%s\n", label, name)
		}
	}
	if last != nil && len(added)+len(changed)+len(gone) == 0 {
		fmt.Fprintf(a.Out, "  No file changed since %s.\n", last.Version)
	}
	a.sayLeft(c)
	if last != nil && c.Spec.Changes == last.Changes {
		fmt.Fprintf(a.Out, "! changes still says what it said for %s: %q\n", last.Version, last.Changes)
	}
	fmt.Fprintln(a.Out)
}

// sayLeft says what in the course folder stays away from the students, and
// what kingo warns of.
func (a *App) sayLeft(c *course.Contents) {
	if len(c.Left) > 0 {
		fmt.Fprintf(a.Out, "Not for your students: %s. Only %s and the three folders go to them, without hidden files.\n",
			strings.Join(c.Left, ", "), course.SpecFile)
	}
	for _, w := range c.Warnings {
		fmt.Fprintln(a.Out, "! "+w)
	}
}

// buildPassword is the password for the file, "" for none, and the check
// for .kingo-built. A course keeps its password: the next build asks for
// it, and --password gives it a new one.
func (a *App) buildPassword(name string, last *course.Built, change bool) (password, check string, err error) {
	locked := last != nil && last.Encrypted
	switch {
	case change:
		if password, err = a.newCoursePassword(); err != nil {
			return "", "", err
		}
		switch {
		case locked && last.HasPassword(password):
			return password, last.PasswordCheck, nil
		case locked:
			fmt.Fprintln(a.Out, "! A new password: your students type it once, at their next update.")
		case last != nil:
			fmt.Fprintf(a.Out, "! The files of %s you built before have no password; whoever has one keeps it.\n", name)
		}
	case locked:
		if password, err = a.askSecret(fmt.Sprintf("Password of %s (the one your students have)", name)); err != nil {
			return "", "", err
		}
		if !last.HasPassword(password) {
			return "", "", fmt.Errorf("that is not the password of %s %s. To give the course a new one: kingo course build --password", name, last.Version)
		}
		return password, last.PasswordCheck, nil
	default:
		return "", "", nil
	}
	check, err = course.NewPasswordCheck(password)
	return password, check, err
}

// newCoursePassword asks for a new password: one kingo makes, or the
// teacher's own, typed twice. From a pipe kingo reads one line.
func (a *App) newCoursePassword() (string, error) {
	if !a.interactive() {
		p, err := a.askSecret("password")
		if err == nil {
			err = course.CheckPassword(p)
		}
		return p, err
	}
	how, err := a.choose("A password for the course", []choice{
		{"Let kingo make one (recommended)", "make"},
		{"Type my own", "own"},
	})
	if err != nil {
		return "", err
	}
	if how == "make" {
		p := course.NewPassword()
		fmt.Fprintf(a.Out, "The password: %s\n", p)
		fmt.Fprintln(a.Out, "Keep it in your password manager. Your students type it once, when they install the course.")
		return p, nil
	}
	p, err := a.askSecret("Password (at least 10 characters)")
	if err != nil {
		return "", err
	}
	if err := course.CheckPassword(p); err != nil {
		return "", err
	}
	again, err := a.askSecret("The same password again")
	if err != nil {
		return "", err
	}
	if again != p {
		return "", errors.New("the two passwords differ; nothing changed")
	}
	return p, nil
}

// fileSize says a file's size: "3 KB", "2.1 MB".
func fileSize(n int64) string {
	if n < 1e6 {
		return fmt.Sprintf("%d KB", max(1, (n+999)/1000))
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + " MB"
}
