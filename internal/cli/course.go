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
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/update"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// courseCmd is for teachers: a course folder becomes one signed file for
// the students (Skizze, "Kurs machen"; plan of step 3). Each part of the
// build adds its command here.
func (a *App) courseCmd() *cobra.Command {
	c := &cobra.Command{
		Use:         "course",
		Short:       "make a course for your students: kp course new <folder>",
		Annotations: map[string]string{levelKey: Teacher},
		Args:        cobra.NoArgs,
		RunE:        func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	c.AddCommand(&cobra.Command{
		Use:   "new <folder>",
		Short: "make a course folder with examples, and your signing key",
		Long: "Makes a course folder, with an example in each part, and your signing key.\n" +
			"The name of the folder is the name of the course,\n" +
			"for example ~/courses/abp-fmba-2027.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error { return a.courseNew(args[0]) },
	})
	build := &cobra.Command{
		Use:   "build [<folder>]",
		Short: "make the course package <course>.kp, signed with your key",
		Long: "Makes the course package <course>.kp in the course folder.\n" +
			"The package is the course in one file, signed with your key.\n" +
			"Upload it to your website or to GitHub.\n" +
			"For a new version, upload the new package to the same place.\n" +
			"Without a folder, kingo-pod builds the course you are in.",
		Args: cobra.MaximumNArgs(1),
	}
	password := build.Flags().Bool("password", false, "lock the course with a password, or give it a new one")
	build.RunE = func(c *cobra.Command, args []string) error { return a.courseBuild(c.Context(), args, *password) }
	preview := &cobra.Command{
		Use:   "preview [<folder>]",
		Short: "see the course as your students will, in a preview project",
		Long: "Puts the course, as it is in its folder, into a preview project:\n" +
			"~/kingo-pod-preview/<course>. The first time, this works like an install.\n" +
			"After that, it works like an update, with the message your students see.\n" +
			"It needs no package, and your students see nothing of it.\n" +
			"Without a folder, kingo-pod takes the course you are in.",
		Args: cobra.MaximumNArgs(1),
	}
	fresh := preview.Flags().Bool("fresh", false, "make the preview project anew, as a new student gets it")
	preview.RunE = func(_ *cobra.Command, args []string) error { return a.coursePreview(args, *fresh) }
	c.AddCommand(preview, build, a.courseKeysCmd())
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
	if err := course.WriteHowTo(dir, update.Source); err != nil {
		return err
	}
	_, made, err := course.NewKey(keyPath, name, a.Now())
	if err != nil {
		return fmt.Errorf("kingo-pod made the course folder, but it could not make your signing key: %w", err)
	}

	fmt.Fprintf(a.Out, "✓ kingo-pod made the course %s in %s:\n", name, a.short(dir))
	for _, row := range [][2]string{
		{course.SpecFile, "title, version, changes, keys"},
		{"course-material/", "what your students read and use"},
		{"ai-briefing/", "what the AI should know about the course"},
		{"ai-skills/", "skills for the AI"},
	} {
		fmt.Fprintf(a.Out, "  %-22s %s\n", row[0], row[1])
	}
	fmt.Fprintln(a.Out)
	if made {
		a.sayNewKey(name, keyPath)
	} else {
		fmt.Fprintf(a.Out, "✓ kingo-pod keeps your signing key for %s: %s\n", name, a.short(keyPath))
		fmt.Fprintln(a.Out, "  So students who installed the course get your new versions too.")
	}
	fmt.Fprintln(a.Out)
	fmt.Fprintf(a.Out, "Next: open %s and fill the folders.\n", filepath.Join(a.short(dir), course.SpecFile))
	fmt.Fprintf(a.Out, "The page %s shows how to publish the course, step by step, with pictures. Open it in your browser.\n", filepath.Join(a.short(dir), course.HowToFile))
	return nil
}

func (a *App) sayNewKey(name, keyPath string) {
	fmt.Fprintf(a.Out, "✓ kingo-pod made your signing key for %s and saved it in %s.\n", name, a.short(keyPath))
	fmt.Fprintln(a.Out, "  Keep a copy in a safe place, such as your password manager. Without it,")
	fmt.Fprintln(a.Out, "  no new version reaches the students who installed the course.")
	fmt.Fprintf(a.Out, "  This command shows the key as one line of text for your password manager:\n    kp course keys show %s\n", name)
}

// courseBuild makes <course>.kingo in the course folder (plan of step 3,
// 3b): it shows what is new since the last file and asks, signs with the
// teacher's key, and with --password, or if the last file had one,
// encrypts. .kingo-built remembers the file for the next build.
func (a *App) courseBuild(ctx context.Context, args []string, newPassword bool) error {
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
	// the network after what this computer can check (simplify of 7q)
	model := c.Spec.Model()
	if err := a.checkCourseModel(ctx, model, last); err != nil {
		return err
	}

	a.showBuild(c, last)
	if a.interactive() {
		what := "kingo-pod signs the package with your signing key. Then you upload it."
		if key == nil {
			// a key from the other computer must come first: a new key
			// locks out the students who have the course (Frank, 4 Dec
			// 2026, on building on another computer)
			what = fmt.Sprintf("This computer has no signing key for %s yet, so kingo-pod makes a new one. If you built this course on another computer before, choose No and add that key first: kp course keys add", c.Name)
		}
		yes, err := a.confirmWith(fmt.Sprintf("Build %s.kp?", c.Name), what)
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
	out := filepath.Join(dir, c.Name+".kp")
	head, err := c.Pack(out, key, password)
	if err != nil {
		return err
	}
	err = course.WriteBuilt(dir, &course.Built{
		Version: c.Spec.Version, Changes: c.Spec.Changes, When: a.Now().UTC().Truncate(time.Second),
		Public: head.Public, Encrypted: head.Encrypted, PasswordCheck: check, Files: c.Files,
		Model: model.ID, Context: model.Context,
	})
	if err != nil {
		return fmt.Errorf("kingo-pod built %s, but it could not save a note about this build in %s: %w", a.short(out), course.BuiltFile, err)
	}

	// as Frank sketched it (4 Dec 2026: "kingo buidl the course package
	// abp-fmba-2027.kingo / version: 1"): what the signature is for ("mit
	// dem hinweis das andere das paket nicht verandern konnen ohne
	// schlussel"), and the fingerprint to compare ("fingerprint zum
	// vergleich kannst du auch ausgeben")
	lock := "none"
	if head.Encrypted {
		lock = "yes"
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod built the course package %s.kp\n", c.Name)
	for _, row := range [][2]string{
		{"Version:", head.Version},
		{"Folder:", a.short(dir)},
		{"Files:", fmt.Sprintf("%d (%s)", len(c.Files), fileSize(head.Size))},
		{"Password:", lock},
		// what the key and the fingerprint are for, in Frank's words (4 Dec
		// 2026): "you need this key to make a legitmate change to this
		// course. Don't share it with others."; "Can be made public. proof
		// that this coursepackage comes from you. share it with the
		// students so they can verify correctness of the package"
		{"Signed:", "with your signing key, " + a.short(keyPath)},
		{"", "You need this key to make a legitimate change to this course."},
		{"", "Don't share it with others."},
		{"Fingerprint:", course.Fingerprint(key.Public)},
		{"", "Can be made public: proof that this course package comes from you."},
		{"", "Share it with your students: their kingo-pod shows it when they"},
		{"", "install the course, so they can check that the package is yours."},
	} {
		fmt.Fprintf(a.Out, "  %-13s %s\n", row[0], row[1])
	}
	if version.Pre(version.Version) {
		// a student on a release does not get a pre-release (step 5, part 5b)
		fmt.Fprintf(a.Err, "! This kingo-pod (%s) is a pre-release, a version for testing. If your course uses something that only this version has, students with a release of kingo-pod can install the course only once the next release is out.\n", version.Version)
	}
	if made {
		fmt.Fprintln(a.Out)
		a.sayNewKey(c.Name, keyPath)
	}
	// the steps after the build (Frank, 4 Dec 2026): kingo install with
	// example.com ("nimm example.com/...", which kingo refuses), not the
	// installer's line; and why the address stays the same
	fmt.Fprintf(a.Out, "\nNext:\n  1. Upload %s.kp to your website or to GitHub.\n", c.Name)
	fmt.Fprintf(a.Out, "  2. Your students can install it with kp install and its address, for example:\n       kp install %s\n", course.ExampleAddress(c.Name))
	fmt.Fprint(a.Out, `  3. For a new version: build again and upload the new package to the
     same place, in place of the old one (on GitHub: a new release, with
     a package of the same name). Your students' kingo-pod looks at that
     address and gets the new version by itself.
`)
	if _, err := os.Stat(filepath.Join(dir, course.HowToFile)); err == nil {
		fmt.Fprintf(a.Out, "Step by step, with pictures: %s\n", filepath.Join(a.short(dir), course.HowToFile))
	}
	return nil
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
			return "", fmt.Errorf("kingo-pod found no course in %s, because there is no %s in this folder or in a folder above it. Name the course folder, for example: kp course build ~/courses/abp-fmba-2027",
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
		return nil, fmt.Errorf("%w. The last package of %s was signed with the key %s. The next package must be signed with the same key, or your students' kingo-pod does not take it. If you have the key in your password manager, add it with: kp course keys add",
			err, name, course.FingerprintOf(last.Public))
	case err != nil:
		return nil, err
	case last != nil && course.FingerprintOf(last.Public) != course.Fingerprint(key.Public):
		return nil, fmt.Errorf("your signing key for %s is not the one that signed the last package, so your students' kingo-pod would not take the new package. Your key has the fingerprint %s. The last package was signed with the key that has the fingerprint %s. If you have the right key in your password manager, put it in place with: kp course keys add --replace",
			name, course.Fingerprint(key.Public), course.FingerprintOf(last.Public))
	}
	return key, nil
}

// showBuild lists what goes into the file: what changed since the last
// one, or, for the first, each file; and what stays out.
func (a *App) showBuild(c *course.Contents, last *course.Built) {
	added, changed, gone := c.Since(last)
	same := last != nil && len(added)+len(changed)+len(gone) == 0
	fmt.Fprintf(a.Out, "You are about to build version %s of the course %s.\n", c.Spec.Version, c.Name)
	switch {
	case last == nil:
		fmt.Fprintf(a.Out, "It is the first version, and it has these %d files:\n", len(c.Files))
	case same:
		fmt.Fprintf(a.Out, "Your last build was version %s (%s).\n", last.Version, when(last.When, a.Now()))
	default:
		fmt.Fprintf(a.Out, "Your last build was version %s (%s). Since then, these files are new, changed or gone:\n", last.Version, when(last.When, a.Now()))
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
	if same {
		fmt.Fprintf(a.Out, "  No file changed since version %s.\n", last.Version)
	}
	a.sayLeft(c)
	if last != nil && c.Spec.Changes == last.Changes {
		fmt.Fprintf(a.Out, "! %s still has the sentence of version %s in changes: %q\n", course.SpecFile, last.Version, last.Changes)
		fmt.Fprintln(a.Out, "  Your students see this sentence when the new version arrives, so it should say what is new.")
	}
	fmt.Fprintln(a.Out)
}

// sayLeft says what in the course folder stays away from the students, and
// what kingo warns of.
func (a *App) sayLeft(c *course.Contents) {
	if len(c.Left) > 0 {
		fmt.Fprintf(a.Out, "Your students do not get %s: %s.\n", leftWhat(c.Left), strings.Join(c.Left, ", "))
		var parts []string
		for _, p := range course.Parts {
			parts = append(parts, p+"/")
		}
		fmt.Fprintf(a.Out, "They get only %s and the folders %s and %s. Hidden files always stay out.\n",
			course.SpecFile, strings.Join(parts[:len(parts)-1], ", "), parts[len(parts)-1])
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
			fmt.Fprintln(a.Out, "! The course gets a new password. Your students type it once, when they get the new version.")
		case last != nil:
			fmt.Fprintf(a.Out, "! The packages of %s that you built before have no password. Anyone who has one of them can still open it.\n", name)
		}
	case locked:
		if password, err = a.askSecret(fmt.Sprintf("Type the password of %s, the one that your students have", name)); err != nil {
			return "", "", err
		}
		if !last.HasPassword(password) {
			return "", "", fmt.Errorf("that is not the password of version %s of %s. To give the course a new password, run: kp course build --password", last.Version, name)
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
	how, err := a.choose("How should the course get its password?", []choice{
		{"Let kingo-pod make one (recommended)", "make"},
		{"Type my own", "own"},
	})
	if err != nil {
		return "", err
	}
	if how == "make" {
		p := course.NewPassword()
		fmt.Fprintf(a.Out, "kingo-pod made this password: %s\n", p)
		fmt.Fprintln(a.Out, "Keep it in your password manager. Your students type it once, when they install the course.")
		return p, nil
	}
	p, err := a.askSecret("Type the password. It needs at least 10 characters.")
	if err != nil {
		return "", err
	}
	if err := course.CheckPassword(p); err != nil {
		return "", err
	}
	again, err := a.askSecret("Type the same password again")
	if err != nil {
		return "", err
	}
	if again != p {
		return "", errors.New("the two passwords are not the same. Nothing changed")
	}
	return p, nil
}

// leftWhat names what stays away from the students: "this file", "these
// folders", "these files and folders".
func leftWhat(left []string) string {
	dirs := 0
	for _, l := range left {
		if strings.HasSuffix(l, "/") {
			dirs++
		}
	}
	switch {
	case len(left) == 1 && dirs == 1:
		return "this folder"
	case len(left) == 1:
		return "this file"
	case dirs == len(left):
		return "these folders"
	case dirs > 0:
		return "these files and folders"
	}
	return "these files"
}

// fileSize says a file's size: "3 KB", "2.1 MB".
func fileSize(n int64) string {
	if n < 1e6 {
		return fmt.Sprintf("%d KB", max(1, (n+999)/1000))
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + " MB"
}

// checkCourseModel asks OpenRouter about the model the course's key names
// for its agents (part 7q), as kp keys does for a student's key: it must
// be there, both agents must reach it, it must hold the context its line
// says, at most, and a provider of it must keep nothing of what it gets. Not again when the last build (last, or nil)
// checked the same model and context: an unchanged course builds offline.
func (a *App) checkCourseModel(ctx context.Context, want keys.Model, last *course.Built) error {
	if want.ID == "" || last != nil && last.Model == want.ID && last.Context == want.Context {
		return nil
	}
	m, err := a.lookUpModel(ctx, want.ID, "kp course build looks it up at OpenRouter, which did not answer. Try again when this computer is online")
	switch {
	case err != nil:
		return fmt.Errorf("the model of the key openrouter in %s: %w", course.SpecFile, err)
	case want.Context > m.Context:
		return fmt.Errorf("the key openrouter in %s says that %s holds %d tokens, but OpenRouter says it holds %d. Write context = %d", course.SpecFile, m.ID, want.Context, m.Context, m.Context)
	}
	// the course pays, and its key enforces zero data retention, as
	// kingo-pod's model passes it (Entscheidungen, 2 Nov 2026)
	switch none, err := a.keepsNothing(ctx, want.ID); {
	case errors.Is(err, keys.ErrOffline):
		return fmt.Errorf("the model of the key openrouter in %s: kp course build asks OpenRouter whether a provider of it keeps nothing, and OpenRouter did not answer. Try again when this computer is online", course.SpecFile)
	case err != nil:
		return fmt.Errorf("the model of the key openrouter in %s: %w", course.SpecFile, err)
	case !none:
		return fmt.Errorf("no provider of %s at OpenRouter promises to keep nothing of what it gets (zero data retention). The course's key must not send your students' work to a provider that keeps it. Choose another model in the line of the key openrouter in %s", want.ID, course.SpecFile)
	}
	return nil
}
