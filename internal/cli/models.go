package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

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

// keyModel is the model the agents take with an OpenRouter key.
type keyModel struct {
	keys.Model        // ID "" for kingo-pod's own, agent.Model
	Course     string // the course whose model it is; "" for the student's choice or kingo-pod's own
}

// String is the model as the student reads it.
func (m keyModel) String() string {
	switch {
	case m.ID == "":
		return agent.ModelName
	case m.Name != "":
		return m.Name
	}
	return m.ID
}

// isCourseKey reports whether k is a course key: an OpenRouter key with
// the name kp gives it, "course key" or "course key <number>".
func isCourseKey(k keys.Key) bool {
	return k.Kind == "openrouter" && courseKeyID.MatchString(k.ID())
}

var courseKeyID = regexp.MustCompile(`^course-key(-[0-9]+)?$`)

// models tells the model of each key, from what it read once per command
// (code review of 7q): the student's choices, the projects, and the
// courses on this laptop as it needs them.
type models struct {
	a        *App
	chosen   keys.Choices
	projects *project.List // nil: they could not be read
	specs    map[string]*course.Spec
	names    []string // the courses on this laptop; nil: not read yet
}

// loadModels reads the student's choices; l are the projects, nil if they
// could not be read. On an error the choices are none.
func (a *App) loadModels(l *project.List) (*models, error) {
	chosen, err := keys.LoadChoices(a.Places.ModelsFile())
	if err != nil {
		chosen = keys.Choices{}
	}
	return &models{a: a, chosen: chosen, projects: l, specs: map[string]*course.Spec{}}, err
}

// spec is the course name as it is on this laptop, nil if it is not.
func (m *models) spec(name string) *course.Spec {
	if name == "" {
		return nil
	}
	if s, ok := m.specs[name]; ok {
		return s
	}
	var s *course.Spec
	if in, err := course.Installed(m.a.Places.Courses(), name); err == nil && in != nil {
		s = &in.Spec
	}
	m.specs[name] = s
	return s
}

// courses are the courses on this laptop.
func (m *models) courses() []string {
	if m.names == nil {
		m.names = []string{}
		entries, _ := os.ReadDir(m.a.Places.Courses())
		for _, e := range entries {
			if e.IsDir() && course.CheckName(e.Name()) == nil && m.spec(e.Name()) != nil {
				m.names = append(m.names, e.Name())
			}
		}
	}
	return m.names
}

// courseOf is the course whose model the course key k takes: that of here
// (the project of this start, or nil) if it takes k, else that of the
// first project that takes it, else the one course on this laptop; ""
// when there is none of these.
func (m *models) courseOf(k keys.Key, here *project.Project) string {
	takes := func(p *project.Project) bool { return p != nil && p.Course != "" && p.Keys["openrouter"] == k.ID() }
	if takes(here) {
		return here.Course
	}
	if m.projects != nil {
		for i := range m.projects.Projects {
			if p := &m.projects.Projects[i]; takes(p) {
				return p.Course
			}
		}
	}
	if names := m.courses(); len(names) == 1 {
		return names[0]
	}
	return ""
}

// ofCourse is the model of the course name: the one the line of its
// OpenRouter key names, else kingo-pod's own.
func (m *models) ofCourse(name string) keyModel {
	km := keyModel{Course: name}
	if s := m.spec(name); s != nil {
		if use := s.Keys["openrouter"]; use.Model != "" {
			km.Model = keys.Model{ID: use.Model, Context: use.Context}
		}
	}
	return km
}

// of is the model the agents take with the OpenRouter key k in here (the
// project of this start; nil: in no project).
func (m *models) of(k keys.Key, here *project.Project) keyModel {
	switch c, chosen := m.chosen[k.ID()]; {
	case isCourseKey(k):
		return m.ofCourse(m.courseOf(k, here))
	case chosen:
		return keyModel{Model: c}
	case here != nil && here.Course != "":
		return m.ofCourse(here.Course)
	}
	return keyModel{}
}

// words say which model the agents take with k, for the list of keys:
// "model GLM 5.3 Flash, the course abp-fmba-2027's"; "" for a key of
// another kind.
func (m *models) words(k keys.Key) string {
	_, chosen := m.chosen[k.ID()]
	switch km := m.of(k, nil); {
	case k.Kind != "openrouter":
		return ""
	case km.Course != "":
		return fmt.Sprintf("model %s, the course %s's", km, km.Course)
	case !isCourseKey(k) && !chosen:
		return "model " + km.String() + ", or the course's in its project"
	default:
		return "model " + km.String()
	}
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

// lookUpModel asks OpenRouter about the model id, for a key: in the words
// kp keys says, which end in "Nothing changed".
func (a *App) lookUpModel(ctx context.Context, id string) (keys.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second) // the whole list: about 1 MB
	defer cancel()
	m, err := keys.LookUpModel(ctx, a.HTTP, a.ModelsURL, id)
	switch {
	case errors.Is(err, keys.ErrOffline):
		return m, fmt.Errorf("kingo-pod could not reach OpenRouter to look up the model %s. Nothing changed. Try again when this laptop is online", id)
	case err != nil:
		return m, fmt.Errorf("%w. Nothing changed", err)
	}
	return m, nil
}

// courseKeyError says that the course key k takes the course's model m,
// and how to use another one.
func courseKeyError(k keys.Key, m keyModel) error {
	return fmt.Errorf("your key %q is a course key, so its agents take the course's model, %s. Nothing changed. To use another model, add a key of your own with it, then pick that key for your project in kp projects (Choose its keys): kp keys add <name> --model <ID>", k.Name, m)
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
	ms, err := a.loadModels(a.projectsOrNil())
	if err != nil {
		return err
	}
	now := ms.of(k, nil)
	switch {
	case isCourseKey(k) && id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "Your key %q is a course key. Its agents take the course's model, %s.\n", k.Name, now)
		return nil
	case isCourseKey(k):
		return courseKeyError(k, now)
	case id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "With your key %q, the agents take the %s.\nTo choose a model, run: kp keys model %q <ID>\n", k.Name, ms.words(k), k.Name)
		return nil
	case id == "":
		if id, err = a.askText(fmt.Sprintf("Paste the ID of a model from openrouter.ai/models, such as anthropic/claude-sonnet-5.5. Type default to take the course's model, or %s. Press Enter to keep %s.", agent.ModelName, now), "", nil); err != nil {
			return err
		}
		if id == "" {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
		if id != "default" {
			if err := keys.CheckModel(id); err != nil {
				return usageError{err.Error()}
			}
		}
	}
	var m keys.Model
	if id != "default" {
		if m, err = a.lookUpModel(ctx, id); err != nil {
			return err
		}
	}
	if err := a.changeModel(k.ID(), m); err != nil {
		return err
	}
	if m.ID == "" {
		fmt.Fprintf(a.Out, "✓ With your key %q, the agents take the course's model in its project, and %s elsewhere.\n", k.Name, agent.ModelName)
	} else {
		fmt.Fprintf(a.Out, "✓ With your key %q, the agents take the model %s now, in every project.\n", k.Name, keyModel{Model: m})
	}
	return nil
}
