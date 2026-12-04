package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// coursePreview puts the course, as it is in its folder, into a preview project
// (plan of step 3, 3d; Skizze, "Kurs machen"): the first time as kingo
// install will, after that as an update, with the message the students
// see. It reads the folder with the rules of kingo course build, but
// makes no file and signs nothing. The preview project and its copy of the
// course are named <course>-preview, so they never touch a real project of
// the course. fresh makes the preview project anew, as a new student gets it.
func (a *App) coursePreview(args []string, fresh bool) error {
	dir, err := a.courseDir(args)
	if err != nil {
		return err
	}
	c, err := course.Collect(dir)
	if err != nil {
		return err
	}
	name := c.Name + course.PreviewSuffix
	place := a.Places.Preview(c.Name)
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	p := l.ByCourse(name)
	switch {
	case p != nil && fresh:
		if err := a.dropPreview(l, p, place); err != nil {
			return err
		}
		p = nil
	case p != nil && !isDir(p.Dir): // its folder is gone: a new one
		if err := a.forget(l, p.ID); err != nil {
			return err
		}
		p = nil
	case p != nil && p.CourseVersion != "":
		if cmp, err := version.Compare(c.Spec.Version, p.CourseVersion); err == nil && cmp < 0 {
			return fmt.Errorf("%s says version %s, but the preview project has the higher version %s already. Your students' kingo-pod never goes back to a lower version. To make a new preview project, as a new student gets it, run: kp course preview --fresh",
				course.SpecFile, c.Spec.Version, p.CourseVersion)
		}
	}

	// whether the course data differs from the last preview's, which kingo
	// leaves in classroom
	newData := false
	if old, err := course.Installed(a.Places.Courses(), name); err == nil && old != nil {
		newData, _ = dataChanged(old.Dir, c.Dir)
	}
	// the course where kingo keeps courses, as kingo install puts it there:
	// only this version, so that a lower one after --fresh counts
	err = fsx.ReplaceDir(a.Places.Course(name), func(tmp string) error {
		at := filepath.Join(tmp, c.Spec.Version)
		if err := os.Mkdir(at, 0o755); err != nil {
			return err
		}
		return c.Copy(at)
	})
	if err != nil {
		return err
	}
	if p == nil {
		p, err = a.makePreview(l, name, place)
	} else {
		err = a.previewAgain(l, p)
	}
	if err != nil {
		return err
	}
	a.sayLeft(c)
	if newData {
		fmt.Fprintf(a.Out, "%s/ changed. The classroom of the preview project keeps the data it has. To load the new data, run kp undo %s and choose \"the beginning\", then \"course data\".\n",
			course.DataFolder, quoteArg(a.short(p.Dir)))
	}
	fmt.Fprintf(a.Out, "\nOpen the preview project as your students will: kpc %s\n", quoteArg(a.short(p.Dir)))
	fmt.Fprintln(a.Out, "Your students get the course only from the package that kp course build makes.")
	return nil
}

// makePreview makes the preview project at place, with the course name in it, as
// kingo install will make a student's project. Its key it leaves to kc.
func (a *App) makePreview(l *project.List, name, place string) (*project.Project, error) {
	if err := a.previewPlaceFree(place); err != nil {
		return nil, err
	}
	res, err := a.newFolder(place, a.short(place))
	if err != nil {
		return nil, err
	}
	return a.makeProject(l, projectToMake{dir: res.Dir, name: name, course: name})
}

// previewAgain puts the course into the preview project p once more: for a new
// version like an update, with the message the students see; for the same
// version, what changed since the last preview. Either way the project gets the
// folder as it is.
func (a *App) previewAgain(l *project.List, p *project.Project) error {
	c, spec := a.projectCourse(p)
	if spec == nil { // projectCourse said why
		return errors.New("kingo-pod could not put the course into the preview project")
	}
	c.New = true // also at the same version
	placed, err := a.place(p, c)
	if err != nil {
		return err
	}
	switch {
	case p.CourseVersion != spec.Version:
		a.sayCourse(p, spec, placed)
	case len(placed.Changed) == 0:
		fmt.Fprintf(a.Err, "✓ Nothing changed in %s %s since your last preview.\n", p.Course, spec.Version)
	default:
		fmt.Fprintf(a.Err, "✓ kingo-pod put version %s of %s into the preview project again. These files changed since your last preview:\n", spec.Version, p.Course)
		a.sayFiles(placed.Changed)
	}
	p.CourseVersion = spec.Version
	return a.saveProjects(l)
}

// previewPlaceFree says whether kingo may make the preview project at place:
// nothing there, or an empty folder.
func (a *App) previewPlaceFree(place string) error {
	fi, err := os.Lstat(place)
	if err != nil {
		return nil
	}
	if entries, _ := os.ReadDir(place); !fi.IsDir() || len(entries) > 0 {
		return fmt.Errorf("%s is there already, and it is not kingo-pod's preview project of this course. Move it away, then try again",
			a.short(place))
	}
	return nil
}

// dropPreview deletes the preview project p for kingo course preview --fresh: its
// folder, if it is at its place, and what kingo keeps for it. A folder the
// teacher moved stays where it is; then the place must be free first, so
// that kingo forgets the old project only when it can make the new one.
func (a *App) dropPreview(l *project.List, p *project.Project, place string) error {
	// p.Dir is a real path (folder.Check); place may lead through a link,
	// as /tmp does on a Mac
	if real, err := filepath.EvalSymlinks(place); err == nil && real == p.Dir {
		if err := os.RemoveAll(p.Dir); err != nil {
			return fmt.Errorf("kingo-pod could not delete the preview project %s: %w", a.short(place), err)
		}
		fmt.Fprintf(a.Out, "✓ kingo-pod deleted the preview project %s.\n", a.short(place))
	} else {
		if err := a.previewPlaceFree(place); err != nil {
			return err
		}
		if isDir(p.Dir) {
			fmt.Fprintf(a.Out, "kingo-pod leaves the old preview project where you moved it, %s, and makes a new one.\n", a.short(p.Dir))
		}
	}
	return a.forget(l, p.ID)
}
