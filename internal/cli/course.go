package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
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
	if err := course.New(dir); err != nil {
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
		fmt.Fprintf(a.Out, "✓ Your signing key for %s: %s\n", name, a.short(keyPath))
		fmt.Fprintln(a.Out, "  Keep a copy in a safe place, such as your password manager. Without it,")
		fmt.Fprintln(a.Out, "  no new version reaches the students who installed the course.")
	} else {
		fmt.Fprintf(a.Out, "✓ kingo keeps your signing key for %s: %s\n", name, a.short(keyPath))
		fmt.Fprintln(a.Out, "  So students who installed the course get your new versions too.")
	}
	fmt.Fprintf(a.Out, "  Fingerprint: %s\n\n", course.Fingerprint(key.Public))
	fmt.Fprintf(a.Out, "Next: open %s and fill the folders.\n", filepath.Join(a.short(dir), course.SpecFile))
	return nil
}
