package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	case in == nil && strings.HasSuffix(name, course.PreviewSuffix):
		text += " · a preview: kingo course preview"
	case in == nil:
		text += " · not installed on this laptop: kingo install <its address>"
	case in.Address == "":
		text += " · from a file: kingo install <a new file> brings its next version"
	case st.Waits != "":
		text += fmt.Sprintf(" · %s waits: %s. Get it: kingo update", st.Waits, st.WaitsWhy)
	case st.Checked.IsZero():
		text += " · not checked yet: kc asks at its next start"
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
	if st := course.LoadState(a.Places.CourseState(p.Course)); st.Waits != "" {
		return finding{warn, fmt.Sprintf("%s %s waits: %s. Get it: kingo update", p.Course, st.Waits, st.WaitsWhy)}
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
		return []finding{{bad, fmt.Sprintf("kingo cannot read its list of courses: %v", err)}}
	}
	var out []finding
	for _, in := range list.Courses {
		if in.Address == "" {
			out = append(out, finding{good, fmt.Sprintf("Course %s %s, from a file", in.Name, in.Version)})
			continue
		}
		h, err := a.askCourse(ctx, in.Address)
		switch {
		case err != nil:
			out = append(out, finding{warn, fmt.Sprintf("kingo cannot reach the course %s at %s: %v. kc starts with the %s you have", in.Name, in.Address, err, in.Version)})
		case h.Course != in.Name || h.Public != in.Public:
			out = append(out, finding{warn, fmt.Sprintf("The address of the course %s holds another course or another teacher's file (%s, key %s)", in.Name, h.Course, course.FingerprintOf(h.Public))})
		default:
			text := fmt.Sprintf("Course %s %s; its server answers", in.Name, in.Version)
			if c, err := version.Compare(h.Version, in.Version); err == nil && c > 0 {
				text += fmt.Sprintf(" and has %s: kc gets it at its next start", h.Version)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return course.Head{}, err
	}
	resp, err := a.courseClient().Do(req)
	if err != nil {
		if u := errors.Unwrap(err); u != nil {
			err = u
		}
		return course.Head{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return course.Head{}, fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	start, err := io.ReadAll(io.LimitReader(resp.Body, headBytes))
	if err != nil {
		return course.Head{}, err
	}
	h, err := course.PeekHead(strings.NewReader(string(start)), int64(len(start)))
	if err != nil {
		return course.Head{}, errors.New(strings.TrimPrefix(err.Error(), "kingo does not take this course file: "))
	}
	return h, nil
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
	os.RemoveAll(filepath.Join(a.Places.Courses(), name))
	os.Remove(a.Places.CourseState(name))
	return nil
}
