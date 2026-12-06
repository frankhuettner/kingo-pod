package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/course"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// The model of a key (part 7q; Frank, 6 Dec 2026: "Am Key"): with an
// OpenRouter key the agents take kingo-pod's model, GLM 5.3 Flash
// (agent.Model), unless the student chose another one for the key. The
// key of a course takes the course's model, which its kingo-course.toml
// may name, and the student cannot change it there: the course pays for
// it. A key is a course's when the course's project takes it as its
// OpenRouter key.

// keyModel is the model the agents take with an OpenRouter key.
type keyModel struct {
	keys.Model        // ID "" for kingo-pod's own, agent.Model
	Course     string // the course whose key it is, and whose model; "" for the key's own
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

// courseOfKey is the course whose project takes k as its OpenRouter key:
// that of here (the project of this start, or nil) first, else the first
// such project's; "" if none. Its spec is nil when the course is not on
// this laptop.
func (a *App) courseOfKey(l *project.List, here *project.Project, k keys.Key) (string, *course.Spec) {
	if k.Kind != "openrouter" || l == nil {
		return "", nil
	}
	uses := func(p *project.Project) bool { return p != nil && p.Course != "" && p.Keys["openrouter"] == k.ID() }
	p := here
	for i := 0; i < len(l.Projects) && !uses(p); i++ {
		p = &l.Projects[i]
	}
	if !uses(p) {
		return "", nil
	}
	in, err := course.Installed(a.Places.Courses(), p.Course)
	if err != nil || in == nil {
		return p.Course, nil
	}
	return p.Course, &in.Spec
}

// modelOf is the model the agents take with the OpenRouter key k in here
// (nil: anywhere): the course's, when k is a course's key (the model its
// [keys] line names, else kingo-pod's own); else the one the student chose
// for k; else kingo-pod's own.
func (a *App) modelOf(l *project.List, here *project.Project, k keys.Key) keyModel {
	if name, spec := a.courseOfKey(l, here, k); name != "" {
		m := keyModel{Course: name}
		if spec != nil {
			if use := spec.Keys["openrouter"]; use.Model != "" {
				m.Model = keys.Model{ID: use.Model, Context: use.Context}
			}
		}
		return m
	}
	m, _ := k.ChosenModel()
	return keyModel{Model: m}
}

// modelWords say which model the agents take with k, for the list of
// keys: "model GLM 5.3 Flash, the course abp-fmba-2027's"; "" for a key
// of another kind.
func (a *App) modelWords(l *project.List, k keys.Key) string {
	if k.Kind != "openrouter" {
		return ""
	}
	m := a.modelOf(l, nil, k)
	if m.Course != "" {
		return fmt.Sprintf("model %s, the course %s's", m, m.Course)
	}
	return "model " + m.String()
}

// projectsForModels are the projects, to tell a course's key; nil when
// they cannot be read (then no key counts as a course's here, and kp says
// why where it reads them for itself).
func (a *App) projectsForModels() *project.List {
	l, err := a.loadProjects()
	if err != nil {
		return nil
	}
	return l
}

// lookUpModel asks OpenRouter about the model id, for a key: in the words
// kp keys says, which end in "Nothing changed".
func (a *App) lookUpModel(ctx context.Context, id string) (keys.Model, error) {
	if err := keys.CheckModel(id); err != nil {
		return keys.Model{}, usageError{err.Error()}
	}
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

// courseKeyError says that the course's key k takes the course's model.
func courseKeyError(k keys.Key, m keyModel) error {
	return fmt.Errorf("your key %q is the key of the course %s, so its agents take the course's model, %s. To use another model, add a key of your own: kp keys add <name> --model <ID>", k.Name, m.Course, m)
}

// keysModel shows or chooses the model of the OpenRouter key name: id
// is the model's ID, "default" for kingo-pod's own, or "" to ask (in a
// terminal) or show it.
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
	i := -1
	for j := range f.Keys {
		if f.Keys[j].ID() == keys.ID(name) {
			i = j
		}
	}
	if i < 0 {
		return a.noKey(f, name)
	}
	k := f.Keys[i]
	if k.Kind != "openrouter" {
		return fmt.Errorf("your key %q is for %s. Only an OpenRouter key takes a model that you choose", k.Name, keys.KindName(k.Kind))
	}
	now := a.modelOf(a.projectsForModels(), nil, k)
	switch {
	case now.Course != "" && id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "Your key %q is the key of the course %s. Its agents take the course's model, %s.\n", k.Name, now.Course, now)
		return nil
	case now.Course != "":
		return courseKeyError(k, now)
	case id == "" && !a.interactive():
		fmt.Fprintf(a.Out, "With your key %q, the agents take the model %s.\nTo choose another, run: kp keys model %q <ID>\n", k.Name, now, k.Name)
		return nil
	case id == "":
		if id, err = a.askText(fmt.Sprintf("Paste the ID of a model from openrouter.ai/models, such as anthropic/claude-sonnet-5.5. Type default for kingo-pod's model, %s. Press Enter to keep %s.", agent.ModelName, now), "", nil); err != nil {
			return err
		}
		if id == "" {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	var m keys.Model
	if id != "default" {
		if m, err = a.lookUpModel(ctx, id); err != nil {
			return err
		}
	}
	if err := foreignSeal(f); err != nil {
		return err
	}
	f.Keys[i].Choose(m)
	if err := f.Save(a.Places.KeysFile()); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ With your key %q, the agents take the model %s now.\n", k.Name, keyModel{Model: m})
	return nil
}
