package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/folder"
	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// courseTry puts the course, as it is in its folder, into a test project
// (plan of step 3, 3d; Skizze, "Kurs machen"): the first time as kingo
// install will, after that as an update, with the message the students
// see. It reads the folder with the rules of kingo course build, but
// makes no file and signs nothing. The test project and its copy of the
// course are named <course>-try, so they never touch a real project of
// the course. fresh makes the test project anew, as a new student gets it.
func (a *App) courseTry(args []string, fresh bool) error {
	dir, err := a.courseDir(args)
	if err != nil {
		return err
	}
	c, err := course.Collect(dir)
	if err != nil {
		return err
	}
	name := c.Name + course.TrySuffix
	place := a.Places.Try(c.Name)
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	p := tryProject(l, name)
	switch {
	case p != nil && fresh:
		if err := a.dropTry(l, p, place); err != nil {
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
			return fmt.Errorf("%s says version %s, lower than %s in the test project. Your students' kingo never goes back to a lower version. To see the course anew: kingo course try --fresh",
				course.SpecFile, c.Spec.Version, p.CourseVersion)
		}
	}

	// the course where kingo keeps courses, as kingo install puts it there:
	// only this version, so that a lower one after --fresh counts
	err = fsx.ReplaceDir(filepath.Join(a.Places.Courses(), name), func(tmp string) error {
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
		p, err = a.makeTry(l, name, place)
	} else {
		err = a.tryAgain(l, p)
	}
	if err != nil {
		return err
	}
	a.sayLeft(c)
	fmt.Fprintf(a.Out, "\nOpen the test project as your students will: kc %s\n", quoteArg(a.short(p.Dir)))
	fmt.Fprintln(a.Out, "Your students get the course only from the file: kingo course build")
	return nil
}

// tryProject is the test project of kingo course try with the course
// name (<course>-try), or nil.
func tryProject(l *project.List, name string) *project.Project {
	for i := range l.Projects {
		if l.Projects[i].Course == name {
			return &l.Projects[i]
		}
	}
	return nil
}

// makeTry makes the test project at place, with the course name in it, as
// kingo install will make a student's project. Its key it leaves to kc.
func (a *App) makeTry(l *project.List, name, place string) (*project.Project, error) {
	if err := a.tryPlaceFree(place); err != nil {
		return nil, err
	}
	made, err := makeDirs(place)
	if err != nil {
		return nil, fmt.Errorf("kingo could not make the folder %s: %w", a.short(place), err)
	}
	res, err := folder.Check(place, a.folderEnv(a.cwd()))
	if err != nil {
		for i := len(made) - 1; i >= 0; i-- {
			os.Remove(made[i])
		}
		return nil, err
	}
	return a.makeProject(l, projectToMake{dir: res.Dir, name: name, keyLater: true, course: name})
}

// tryAgain puts the course into the test project p once more: for a new
// version like an update, with the message the students see; for the same
// version, what changed since the last try. Either way the project gets the
// folder as it is.
func (a *App) tryAgain(l *project.List, p *project.Project) error {
	c, spec := a.projectCourse(p)
	if spec == nil { // projectCourse said why
		return errors.New("kingo could not put the course into the test project")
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
		fmt.Fprintf(a.Err, "✓ Nothing changed in %s %s since your last try.\n", p.Course, spec.Version)
	default:
		fmt.Fprintf(a.Err, "✓ %s %s again, with what changed since your last try:\n", p.Course, spec.Version)
		a.sayFiles(placed.Changed)
	}
	p.CourseVersion = spec.Version
	return a.saveProjects(l)
}

// tryPlaceFree says whether kingo may make the test project at place:
// nothing there, or an empty folder.
func (a *App) tryPlaceFree(place string) error {
	fi, err := os.Lstat(place)
	if err != nil {
		return nil
	}
	if entries, _ := os.ReadDir(place); !fi.IsDir() || len(entries) > 0 {
		return fmt.Errorf("%s is there already, and it is not the test project of kingo course try. Move it away, then try again",
			a.short(place))
	}
	return nil
}

// dropTry deletes the test project p for kingo course try --fresh: its
// folder, if it is at its place, and what kingo keeps for it. A folder the
// teacher moved stays where it is; then the place must be free first, so
// that kingo forgets the old project only when it can make the new one.
func (a *App) dropTry(l *project.List, p *project.Project, place string) error {
	// p.Dir is a real path (folder.Check); place may lead through a link,
	// as /tmp does on a Mac
	if real, err := filepath.EvalSymlinks(place); err == nil && real == p.Dir {
		if err := os.RemoveAll(p.Dir); err != nil {
			return fmt.Errorf("kingo could not delete the test project %s: %w", a.short(place), err)
		}
		fmt.Fprintf(a.Out, "✓ kingo deleted the test project %s.\n", a.short(place))
	} else {
		if err := a.tryPlaceFree(place); err != nil {
			return err
		}
		if isDir(p.Dir) {
			fmt.Fprintf(a.Out, "kingo leaves the old test project where you moved it, %s, and makes a new one.\n", a.short(p.Dir))
		}
	}
	return a.forget(l, p.ID)
}
