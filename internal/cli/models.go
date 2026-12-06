package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// The model of a key (part 7q; Frank, 6 Dec 2026: "Am Key"; code review
// of 7q). A course key, the key kp names "course key" (or "course key 2",
// newKeyName) and tells students to use, takes the course's model: the
// model of the course whose project takes it, or of the one course on the
// laptop; the course pays, so the student cannot change it. Every other
// OpenRouter key is the student's own: the model chosen for it
// (models.toml) counts everywhere; without one it takes the course's
// model in a course's project and kingo-pod's own (agent.Model)
// elsewhere. A course names its model in the line of its OpenRouter key.

// courseKeyName is the name kp gives a course's OpenRouter key, and the
// one the workbooks and kp's own hints use.
const courseKeyName = "course key"

// addCourseKey is the command that adds it.
const addCourseKey = `kp keys add "` + courseKeyName + `"`

// courseKeyID: a course key's ID, as newKeyName numbers them.
var courseKeyID = regexp.MustCompile("^" + regexp.QuoteMeta(keys.ID(courseKeyName)) + `(-[0-9]+)?$`)

// isCourseKey reports whether name is a course key's name.
func isCourseKey(name string) bool { return courseKeyID.MatchString(keys.ID(name)) }

// modelFrom is where the model of a key comes from.
type modelFrom int

const (
	noModel     modelFrom = iota // not an OpenRouter key
	fromKingo                    // kingo-pod's own: a key of one's own without a choice, outside a course's project
	fromChoice                   // the student's choice for the key
	fromCourse                   // a course key: the course's (Course; "" while no course takes it)
	fromProject                  // a key of one's own without a choice, in the project of the course Course
	fromBroken                   // unknown: models.toml cannot be read
)

// keyModel is the model the agents take with an OpenRouter key, and
// where it comes from.
type keyModel struct {
	keys.Model // the zero Model: kingo-pod's own, agent.Model
	From       modelFrom
	Course     string
}

// String is the model as the student reads it.
func (m keyModel) String() string {
	switch {
	case m.From == fromBroken:
		return "the model that models.toml names, which kingo-pod cannot read"
	case m.ID == "":
		return agent.ModelName
	case m.Name != "":
		return m.Name
	}
	return m.ID
}

// words say which model the agents take with a key, for the list of
// keys: "model GLM 5.3 Flash, the course abp-fmba-2027's"; "" for a key
// of another kind.
func (m keyModel) words() string {
	if m.From == noModel {
		return ""
	}
	return "model " + m.which()
}

// which says the model and where it comes from: "GLM 5.3 Flash, the
// course abp-fmba-2027's".
func (m keyModel) which() string {
	switch m.From {
	case fromBroken:
		return "unknown: kingo-pod cannot read models.toml"
	case fromCourse:
		if m.Course != "" {
			return fmt.Sprintf("%s, the course %s's", m, m.Course)
		}
		return fmt.Sprintf("%s, the course's", m)
	case fromKingo:
		return fmt.Sprintf("%s, or the course's in its project", m)
	}
	return m.String()
}

// models tells the model of each key, from what it reads once per command
// and only when it needs it (code review of 7q): the student's choices,
// the projects, and the courses on this laptop.
type models struct {
	chosen    keys.Choices
	err       error // models.toml cannot be read
	projects  func() *project.List
	courses   func() map[string]*course.Spec
	installed func() []course.Install // the courses kp installed (courses.toml)
}

// loadModels reads the student's choices; l are the projects (nil: read
// them when needed), courses the courses on this laptop (nil: read them
// when needed). err says that models.toml cannot be read; then of says so
// for every key of one's own.
func (a *App) loadModels(l *project.List, courses func() map[string]*course.Spec) (*models, error) {
	m := &models{projects: func() *project.List { return l }, courses: courses}
	if l == nil {
		m.projects = sync.OnceValue(a.projectsOrNil)
	}
	if courses == nil {
		m.courses = sync.OnceValue(a.coursesHere)
	}
	m.installed = sync.OnceValue(func() []course.Install {
		list, err := course.LoadInstalls(a.Places.CoursesFile())
		if err != nil {
			return nil
		}
		return list.Courses
	})
	if m.chosen, m.err = keys.LoadChoices(a.Places.ModelsFile()); m.err != nil {
		m.err = fmt.Errorf("kingo-pod cannot read the models of your keys (%s): %w. Correct the file, or delete it and choose the models again: kp keys model <name> <ID>", a.short(a.Places.ModelsFile()), m.err)
	}
	return m, m.err
}

// coursesHere are the courses on this laptop, each as kingo keeps its
// newest version: also a teacher's preview, which courses.toml does not
// list (appPorts must count its apps too) and whose folder's name is no
// course name.
func (a *App) coursesHere() map[string]*course.Spec {
	out := map[string]*course.Spec{}
	entries, _ := os.ReadDir(a.Places.Courses())
	for _, e := range entries { // a preview's name ends in -preview
		if in, err := course.Installed(a.Places.Courses(), e.Name()); err == nil && in != nil {
			out[e.Name()] = &in.Spec
		}
	}
	return out
}

// courseKey is the model of the course key name in here (the project of
// this start, or nil): the model of the course of here if it takes the
// key, else of the first project's that takes it, else of the one course
// kp installed on this laptop; kingo-pod's own when there is none of
// these.
func (m *models) courseKey(name string, here *project.Project) keyModel {
	return m.ofCourse(m.courseOf(keys.ID(name), here), fromCourse)
}

// courseOf is the course whose model the course key id takes (courseKey).
func (m *models) courseOf(id string, here *project.Project) string {
	takes := func(p *project.Project) bool { return p != nil && p.Course != "" && p.Keys["openrouter"] == id }
	if takes(here) {
		return here.Course
	}
	if l := m.projects(); l != nil {
		for i := range l.Projects {
			if p := &l.Projects[i]; takes(p) {
				return p.Course
			}
		}
	}
	// installed only: a teacher's preview is no course a student's key
	// pays for (final code review of 7q)
	if in := m.installed(); len(in) == 1 {
		return in[0].Name
	}
	return ""
}

// ofCourse is the model of the course name, from: the one the line of its
// OpenRouter key names, else kingo-pod's own.
func (m *models) ofCourse(name string, from modelFrom) keyModel {
	km := keyModel{From: from, Course: name}
	if s := m.courses()[name]; s != nil {
		km.Model = s.Model()
	}
	return km
}

// of is the model the agents take with the key k in here (the project of
// this start; nil: in no project); noModel for a key that is not
// OpenRouter's.
func (m *models) of(k keys.Key, here *project.Project) keyModel {
	c, chosen := m.chosen[k.ID()]
	switch {
	case k.Kind != "openrouter":
		return keyModel{}
	case isCourseKey(k.Name):
		return m.courseKey(k.Name, here)
	case m.err != nil:
		return keyModel{From: fromBroken}
	case chosen:
		return keyModel{Model: c, From: fromChoice}
	}
	return m.inProject(here)
}

// inProject is the model of a key of one's own without a choice in here:
// the course's in a course's project, else kingo-pod's own. kp status
// says it where kpc will ask for one of several keys.
func (m *models) inProject(here *project.Project) keyModel {
	if here != nil && here.Course != "" {
		return m.ofCourse(here.Course, fromProject)
	}
	return keyModel{From: fromKingo}
}

// projectsOrNil are the projects, nil when they cannot be read (then no
// course's project takes a key here; kp says why where it needs them).
func (a *App) projectsOrNil() *project.List {
	l, err := a.loadProjects()
	if err != nil {
		return nil
	}
	return l
}

// lookUpModel asks OpenRouter about the model id; offline is what kp says
// when OpenRouter does not answer.
func (a *App) lookUpModel(ctx context.Context, id, offline string) (keys.Model, error) {
	m, err := keys.LookUpModel(ctx, a.HTTP, a.ModelsURL, id)
	if errors.Is(err, keys.ErrOffline) {
		return m, errors.New(offline)
	}
	return m, err
}

// lookUpForKey is lookUpModel for a key: in the words kp keys says.
func (a *App) lookUpForKey(ctx context.Context, id string) (keys.Model, error) {
	m, err := a.lookUpModel(ctx, id, fmt.Sprintf("kingo-pod could not reach OpenRouter to look up the model %s. Try again when this laptop is online", id))
	if err != nil {
		return m, fmt.Errorf("%w. Nothing changed", err)
	}
	return m, nil
}

// courseKeyError says that the course key name takes the course's model
// m, and how to use another one.
func courseKeyError(name string, m keyModel) error {
	return fmt.Errorf("your key %q is a course key, so its agents take the course's model, %s. Nothing changed. To use another model, add a key of your own with it, then pick that key for your project in kp projects (Choose its keys): kp keys add <name> --model <ID>", name, m)
}

// changeModel saves the choice of the key id: m, or none for Model{}.
func (a *App) changeModel(id string, m keys.Model) error {
	return keys.ChangeChoices(a.Places.ModelsFile(), a.Places.ModelsLock(), func(c keys.Choices) {
		if m.ID == "" {
			delete(c, id)
		} else {
			c[id] = m
		}
	})
}

// forgetModel forgets the model chosen for the OpenRouter key k, if there
// is one: a key that is removed, or new under an old name.
func (a *App) forgetModel(k keys.Key) {
	if k.Kind != "openrouter" {
		return
	}
	if err := a.changeModel(k.ID(), keys.Model{}); err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not forget the model of the key %q: %v\n", k.Name, err)
	}
}

// modelAnswer checks an answer to keysModel's question: a model's ID,
// default, or nothing.
func modelAnswer(s string) error {
	switch strings.TrimSpace(s) {
	case "", "default":
		return nil
	}
	return keys.CheckModel(strings.TrimSpace(s))
}

// keysModel shows or chooses the model of the OpenRouter key name: id
// is the model's ID, "default" for no choice, or "" to ask (in a
// terminal) or show it. What needs no network is refused before the
// lookup; the choice is saved right after it (code review of 7q).
func (a *App) keysModel(ctx context.Context, name, id string) error {
	if id != "" && id != "default" {
		if err := keys.CheckModel(id); err != nil {
			return usageError{err.Error()}
		}
	}
	f, _, err := a.loadKeys()
	if err != nil {
		return err
	}
	k, ok := f.Find(name)
	if !ok {
		return a.noKey(f, name)
	}
	if k.Kind != "openrouter" {
		return fmt.Errorf("your key %q is for %s. Only an OpenRouter key takes a model that you choose", k.Name, keys.KindName(k.Kind))
	}
	ms, _ := a.loadModels(nil, nil)
	now := ms.of(k, nil)
	switch {
	case now.From == fromCourse && id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "Your key %q is a course key. Its agents take the course's model, %s.\n", k.Name, now)
		return nil
	case now.From == fromCourse:
		return courseKeyError(k.Name, now)
	case now.From == fromBroken:
		return ms.err
	case id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "With your key %q, the agents take the %s.\nTo choose a model, run: kp keys model %q <ID>\n", k.Name, now.words(), k.Name)
		return nil
	case id == "":
		if id, err = a.askText(fmt.Sprintf("Paste the ID of a model from openrouter.ai/models, such as anthropic/claude-sonnet-5.5. Type default to take the course's model, or %s. Press Enter to keep %s.", agent.ModelName, now), "", modelAnswer); err != nil {
			return err
		}
		if id == "" {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	var m keys.Model
	if id != "default" {
		if m, err = a.lookUpForKey(ctx, id); err != nil {
			return err
		}
	}
	if err := a.changeModel(k.ID(), m); err != nil {
		return err
	}
	if m.ID == "" {
		fmt.Fprintf(a.Out, "✓ With your key %q, the agents take the course's model in its project, and %s elsewhere.\n", k.Name, agent.ModelName)
	} else {
		fmt.Fprintf(a.Out, "✓ With your key %q, the agents take the model %s now, in every project.\n", k.Name, keyModel{Model: m, From: fromChoice})
		a.retentionNote(ctx, m)
	}
	return nil
}

// retentionNote says, for a model a student chose for a key of their own,
// when no provider of it at OpenRouter promises to keep nothing (zero
// data retention): kingo-pod's model was chosen as one that has such
// providers (Entscheidungen, 2 Nov 2026), as a course's key requires.
func (a *App) retentionNote(ctx context.Context, chosen keys.Model) {
	m := keyModel{Model: chosen, From: fromChoice}
	switch none, err := a.keepsNothing(ctx, m.ID); {
	case err != nil:
		fmt.Fprintf(a.Out, "  kingo-pod could not ask OpenRouter whether the providers of %s keep what your agent sends: %v. They may.\n", m, err)
	case !none:
		fmt.Fprintf(a.Out, "  The providers of %s at OpenRouter may keep what your agent sends: none of them promises to keep nothing.\n", m)
	}
}

// keepsNothing asks OpenRouter whether a provider of the model id keeps
// nothing of what it gets (keys.KeepsNothing).
func (a *App) keepsNothing(ctx context.Context, id string) (bool, error) {
	return keys.KeepsNothing(ctx, a.HTTP, a.ZDRURL, id)
}
