package cli

import (
	"fmt"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// ensure puts kingo's files, and the project's course, into the project
// (project.Ensure), says what the student should know, and returns the
// course as Ensure took it, with its kingo-course.toml (projectCourse).
// The course's
// version it notes only after all of it went in, so that the next start
// finishes an update that stopped (plan of step 3).
func (a *App) ensure(p *project.Project) (*project.Course, *course.Spec, error) {
	c, spec := a.projectCourse(p)
	placed, err := a.place(p, c)
	if err != nil {
		return nil, nil, err
	}
	if spec != nil {
		a.sayCourse(p, spec, placed)
		p.CourseVersion = spec.Version
	}
	return c, spec, nil
}

// place puts kingo's files and the course c into p (project.Ensure), and
// says what kingo found there.
func (a *App) place(p *project.Project, c *project.Course) (project.Placed, error) {
	res, err := project.Ensure(p.Dir, p.ID, p.AgentsMD, a.Now(), c)
	if err != nil {
		return project.Placed{}, err
	}
	for _, n := range res.Notes {
		fmt.Fprintln(a.Err, "! "+n)
	}
	p.AgentsMD = res.Sum
	return res.Placed, nil
}

// projectCourse is the course of p as Ensure takes it, and its
// kingo-course.toml; nil, nil for a project without a course. A course
// that is not on this laptop (or only older than the project's) gives a
// Course without Dir: the project starts without the course's files.
func (a *App) projectCourse(p *project.Project) (*project.Course, *course.Spec) {
	if p.Course == "" {
		return nil, nil
	}
	c := &project.Course{Name: p.Course, Written: a.Places.Written(p.ID)}
	in, err := course.Installed(a.Places.Courses(), p.Course)
	switch {
	case err != nil:
		fmt.Fprintf(a.Err, "! kingo-pod cannot read the course %s: %v. The project %s starts without the course's new files.\n", p.Course, err, p.Name)
		return c, nil
	case in == nil:
		fmt.Fprintf(a.Err, "! The course %s is not on this laptop. The project %s starts without the course's new files.\n", p.Course, p.Name)
		return c, nil
	}
	if p.CourseVersion != "" {
		if cmp, err := version.Compare(in.Spec.Version, p.CourseVersion); err == nil && cmp < 0 {
			fmt.Fprintf(a.Err, "! kingo-pod has only version %s of the course %s on this laptop, but the project %s already had version %s. "+
				"The project starts without the course's new files.\n", in.Spec.Version, p.Course, p.Name, p.CourseVersion)
			return c, nil
		}
	}
	c.Title, c.Version, c.Dir, c.Lines = in.Spec.Title, in.Spec.Version, in.Dir, in.Spec.Ignore.Lines
	c.Apps = in.Spec.Apps.On
	c.New = p.CourseVersion != in.Spec.Version
	return c, &in.Spec
}

// sayCourse tells what a new version of the course brought: its changes,
// and at most 10 files (plan of step 3).
func (a *App) sayCourse(p *project.Project, spec *course.Spec, placed project.Placed) {
	switch {
	case p.CourseVersion == spec.Version:
		return
	case p.CourseVersion == "":
		fmt.Fprintf(a.Err, "✓ kingo-pod put version %s of the course %s into your project %s.\n", spec.Version, p.Course, p.Name)
		return
	}
	fmt.Fprintf(a.Err, "✓ kingo-pod installed version %s of the course %s. You had version %s.\n  What is new: %s\n", spec.Version, p.Course, p.CourseVersion, spec.Changes)
	a.sayFiles(placed.Changed)
}

// sayFiles lists at most 10 files.
func (a *App) sayFiles(files []string) {
	for i, f := range files {
		if i == 10 {
			fmt.Fprintf(a.Err, "  and %d more\n", len(files)-i)
			break
		}
		fmt.Fprintln(a.Err, "  "+f)
	}
}
