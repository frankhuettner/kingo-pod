package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// courseRows are what status says of the course of p: its title and
// version and how kc's last question to its server went; with all, its
// address and key. status asks no server itself (plan of step 3).
func (a *App) courseRows(p *project.Project, all bool) [][2]string {
	if p == nil || p.Course == "" {
		return nil
	}
	name := p.Course
	cur, _ := course.Installed(a.Places.Courses(), name)
	title, v := name, p.CourseVersion
	if cur != nil {
		if cur.Spec.Title != "" {
			title = cur.Spec.Title
		}
		if v == "" {
			v = cur.Spec.Version
		}
	}
	text := strings.TrimSpace(title + " " + v)
	in := a.installed(name)
	st := course.LoadState(a.Places.CourseState(name))
	switch {
	case in == nil && course.IsPreview(name):
		text += " · a preview: kp course preview"
	case in == nil:
		text += " · not installed on this laptop: kp install <its address>"
	case in.Address == "":
		text += " · from a package file: kp install <its new package> brings its next version"
	case st.Waits != nil:
		text += fmt.Sprintf(" · %s waits: %s. Get it: kp update", st.Waits.Version, st.Waits.Why)
	case st.Checked.IsZero():
		text += " · not checked yet: kpc asks at its next start"
	case st.Missed != "":
		text += fmt.Sprintf(" · not checked: %s (%s)", st.Missed, when(st.Checked, a.Now()))
	default:
		text += " · up to date (checked " + when(st.Checked, a.Now()) + ")"
	}
	rows := [][2]string{{"Course", text}}
	if cur != nil && cur.Spec.Version == v && cur.Spec.Changes != "" {
		rows = append(rows, [2]string{"", "What is new: " + cur.Spec.Changes})
	}
	if all && in != nil {
		if in.Address != "" {
			rows = append(rows, [2]string{"", "from " + in.Address})
		}
		rows = append(rows, [2]string{"", "signed with the key " + course.FingerprintOf(in.Public)})
	}
	return rows
}

// courseFinding: a version of p's course waits for kingo update.
func (a *App) courseFinding(p *project.Project) finding {
	if p == nil || p.Course == "" || a.installed(p.Course) == nil {
		return finding{}
	}
	if st := course.LoadState(a.Places.CourseState(p.Course)); st.Waits != nil {
		return finding{warn, fmt.Sprintf("Version %s of the course %s is ready. kingo-pod did not put it in yet, because %s. Run kp update to get it", st.Waits.Version, p.Course, st.Waits.Why)}
	}
	return finding{}
}

// installed is what courses.toml says of the course name, or nil.
func (a *App) installed(name string) *course.Install {
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return nil
	}
	return list.Find(name)
}

// courseFindings ask the server of each course installed from an address
// now (kingo doctor): whether it answers, and which version it has.
func (a *App) courseFindings(ctx context.Context) []finding {
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return []finding{{bad, fmt.Sprintf("kingo-pod cannot read its list of courses: %v", err)}}
	}
	var out []finding
	for _, in := range list.Courses {
		if in.Address == "" {
			out = append(out, finding{good, fmt.Sprintf("You installed the course %s %s from a package file. A new version comes only with kp install and the new package", in.Name, in.Version)})
			continue
		}
		h, err := a.askCourse(ctx, in.Address)
		switch {
		case err != nil:
			out = append(out, finding{warn, fmt.Sprintf("kingo-pod could not check the course %s at %s: %v. kpc starts the course with the version you have, %s", in.Name, in.Address, err, in.Version)})
		case h.Course != in.Name || h.Public != in.Public:
			out = append(out, finding{warn, fmt.Sprintf("The address of the course %s holds another course, or a package with another teacher's key. The package there is %s, signed with the key %s. kpc starts the course with the version you have. Ask your teacher about the address", in.Name, h.Course, course.FingerprintOf(h.Public))})
		default:
			text := fmt.Sprintf("The server of the course %s answers. You have version %s", in.Name, in.Version)
			if c, err := version.Compare(h.Version, in.Version); err == nil && c > 0 {
				text += fmt.Sprintf(". The server has version %s, and kpc gets it at its next start", h.Version)
			}
			out = append(out, finding{good, text})
		}
	}
	return out
}

// askCourse reads the head of the course file at addr, within 10 s.
func (a *App) askCourse(ctx context.Context, addr string) (course.Head, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ans, err := a.askFile(ctx, addr, nil)
	switch {
	case err != nil:
		return course.Head{}, err
	case ans.status != http.StatusOK:
		return course.Head{}, fmt.Errorf("the server answered with the error %d", ans.status)
	}
	ans.body.Close()
	if ans.headErr != nil {
		return course.Head{}, errors.New(refusedWhy(ans.headErr))
	}
	return ans.head, nil
}

// forgetCourse deletes what kingo keeps of the course name: its note in
// courses.toml (address, key, password), its copies and its state.
func (a *App) forgetCourse(name string) error {
	list, err := course.LoadInstalls(a.Places.CoursesFile())
	if err != nil {
		return err
	}
	if list.Remove(name) {
		if err := list.Save(a.Places.CoursesFile()); err != nil {
			return err
		}
	}
	os.RemoveAll(a.Places.Course(name))
	os.Remove(a.Places.CourseState(name))
	return nil
}
