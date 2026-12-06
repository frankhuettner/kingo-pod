package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/agent"
	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// keysCmd is `kingo keys`: the list is the menu; direct forms serve
// workbooks and scripts (Skizze, Runde 29).
func (a *App) keysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:         "keys",
		Short:       "your keys: add, replace, remove, check",
		Annotations: map[string]string{levelKey: Student},
		Args:        cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return a.keysMenu(c.Context())
		},
	}
	var replace bool
	var kind, model string
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "add a key; kingo-pod asks you to paste it",
		Long: "Adds a key under a short name. kingo-pod asks you to paste it.\n" +
			"From a pipe, it reads one line.\n" +
			"kingo-pod knows keys of OpenRouter and Anthropic by their beginning.\n" +
			"For any other key, it asks what the key is for.\n" +
			"With an OpenRouter key, the agents take kingo-pod's model, " + agent.ModelName + ",\n" +
			"unless you choose another with --model.",
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.keysAdd(c.Context(), args[0], kind, model, replace)
		},
	}
	add.Flags().BoolVar(&replace, "replace", false, "replace a key of this name without asking")
	add.Flags().StringVar(&kind, "kind", "", "what the key is for, such as naver, if kingo-pod asks")
	add.Flags().StringVar(&model, "model", "", "the model of an OpenRouter key, by its `ID`")
	chooseModel := &cobra.Command{
		Use:   "model <name> [<ID>|default]",
		Short: "show or choose the model the agents take with an OpenRouter key",
		Long: "Shows or chooses the model the agents take with an OpenRouter key.\n" +
			"Copy the model's ID from openrouter.ai/models,\n" +
			"such as anthropic/claude-sonnet-5.5.\n" +
			"default goes back to kingo-pod's model, " + agent.ModelName + ".\n" +
			"The key of a course takes the course's model.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			id := ""
			if len(args) == 2 {
				id = args[1]
			}
			return a.keysModel(c.Context(), args[0], id)
		},
	}
	check := &cobra.Command{
		Use:   "check [<name>]",
		Short: "ask the provider whether a key works and what it may still spend",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			return a.keysCheck(c.Context(), name)
		},
	}
	var yes bool
	remove := &cobra.Command{
		Use:   "remove <name>",
		Short: "remove a key",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.keysRemove(args[0], yes)
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "remove without asking")
	get := &cobra.Command{
		Use:    "get <name>",
		Short:  "print a key, for the sandbox (nono) only",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return a.keysGet(args[0])
		},
	}
	cmd.AddCommand(add, chooseModel, check, remove, get)
	return cmd
}

// The texts about a key that kc, kingo status and kingo doctor share.
const noKeyYet = "have no key for the model yet. Add one: " + addCourseKey

func rejected(k keys.Key) string {
	return fmt.Sprintf("%s does not accept your key %q any more. Replace it: kp keys add %q --replace", keys.KindName(k.Kind), k.Name, k.Name)
}

// errUnchecked: kingo knows no way to ask the provider about a key of
// this kind; it keeps the key as the student gave it.
var errUnchecked = errors.New("kingo-pod cannot check keys of this kind")

func (a *App) loadKeys() (*keys.File, keys.Checks, error) {
	f, err := keys.Load(a.Places.KeysFile())
	if err != nil {
		return nil, nil, err
	}
	return f, keys.LoadChecks(a.checksFile()), nil
}

func (a *App) checksFile() string { return filepath.Join(a.Places.State, "checks.toml") }

// checkKey asks the provider about one key and remembers what it said:
// OpenRouter also says the credit, Anthropic only whether it takes the
// key. Of any other kind kingo checks nothing (errUnchecked).
func (a *App) checkKey(ctx context.Context, f *keys.File, k keys.Key, checks keys.Checks, wait time.Duration) (keys.Credit, error) {
	var credit keys.Credit
	if !slices.Contains(keys.Kinds, k.Kind) {
		return credit, errUnchecked
	}
	value, err := a.keyValue(ctx, f, k) // Touch ID, if it guards the key: before the clock runs
	if err != nil {
		return credit, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	switch k.Kind {
	case "openrouter":
		credit, err = keys.CheckOpenRouter(ctx, a.HTTP, a.OpenRouterURL, value)
	case "anthropic":
		err = keys.CheckAnthropic(ctx, a.HTTP, a.AnthropicURL, value)
	}
	switch {
	case err == nil:
		checks[k.ID()] = keys.Check{Checked: a.Now(), Credit: credit}
	case errors.Is(err, keys.ErrRejected):
		checks[k.ID()] = keys.Check{Checked: a.Now(), Rejected: true}
	}
	return credit, err
}

func (a *App) keysAdd(ctx context.Context, name, kind, modelID string, replace bool) error {
	if err := keys.CheckName(name); err != nil {
		return usageError{err.Error()}
	}
	if kind != "" {
		if err := keys.CheckKind(kind); err != nil {
			return usageError{err.Error()}
		}
	}
	if modelID != "" {
		if err := keys.CheckModel(modelID); err != nil {
			return usageError{err.Error()}
		}
	}
	f, checks, err := a.loadKeys()
	if err != nil {
		return err
	}
	if err := foreignSeal(f); err != nil {
		return err
	}
	old, existed := f.Find(name)
	// What can be refused without the network comes before the model's
	// lookup, and the lookup before the key is pasted: nobody pastes a key
	// for a model kp then refuses (code review of 7q). A model belongs
	// only to an OpenRouter key: with --model, a pasted key of another
	// kind is refused right after the paste, without a question about its
	// kind (final code review of 7q).
	switch {
	case modelID == "":
	case kind != "" && kind != "openrouter" || existed && old.Kind != "openrouter":
		return usageError{"--model is for an OpenRouter key: the agents take its model"}
	case isCourseKey(name):
		ms, _ := a.loadModels(nil, nil)
		return courseKeyError(name, ms.courseKey(name, nil))
	default:
		kind = "openrouter"
	}
	if existed && !replace {
		if !a.interactive() {
			return fmt.Errorf("you already have a key named %q. To replace it, run: kp keys add %q --replace", old.Name, old.Name)
		}
		yes, err := a.confirm(fmt.Sprintf("Replace your key %q (%s)?", old.Name, old.Masked()))
		if err != nil {
			return err
		}
		if !yes {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	var model keys.Model
	if modelID != "" {
		if model, err = a.lookUpForKey(ctx, modelID); err != nil {
			return err
		}
		// the keys as they are after the lookup; a key of this name that
		// came or went meanwhile would skip the question above or ask it
		// for nothing
		if f, checks, err = a.loadKeys(); err != nil {
			return err
		}
		var still bool
		if old, still = f.Find(name); still != existed {
			return fmt.Errorf("your keys changed while kingo-pod asked OpenRouter. Nothing changed. Run it again: kp keys add %q --model %s", name, modelID)
		}
	}
	if a.interactive() {
		// the disk's check while the student pastes the key (saveKey waits
		// for its answer)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go a.disk(ctx)
	}
	value, err := a.askSecret("Paste your key, then press Enter. The key stays hidden on the screen.")
	if err != nil {
		return err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("you gave no key. Nothing changed")
	}
	if err := keys.CheckValue(value); err != nil {
		return fmt.Errorf("%w. Nothing changed", err)
	}
	if kind, err = a.keyKind(name, value, kind); err != nil {
		return err
	}
	if existed && old.Kind != kind {
		return fmt.Errorf("your key %q is for %s, and this one is for %s. Nothing changed. Give the new key a name of its own: kp keys add <name>",
			old.Name, keys.KindName(old.Kind), keys.KindName(kind))
	}
	k := keys.Key{Name: name, Kind: kind, Value: value, Added: a.Now()}
	if err := a.saveKey(ctx, f, checks, k, existed); err != nil {
		return err
	}
	switch {
	case modelID != "":
		if err := a.changeModel(k.ID(), model); err != nil {
			return fmt.Errorf("kingo-pod saved your key %q, but not its model: %w. Choose it again: kp keys model %q %s", k.Name, err, k.Name, modelID)
		}
		fmt.Fprintf(a.Out, "  With it, the agents take the model %s, in every project.\n", keyModel{Model: model, From: fromChoice})
		a.retentionNote(ctx, model)
	case !existed: // a new key starts without one
		a.forgetModel(k)
	default: // a key that replaces one keeps its model
		if ms, _ := a.loadModels(nil, nil); ms.of(k, nil).From == fromChoice {
			fmt.Fprintf(a.Out, "  It keeps its model, %s.\n", ms.of(k, nil))
		}
	}
	return nil
}

// keyKind is what a key is for: what the student said (--kind), else what
// its beginning says, else what the student answers.
func (a *App) keyKind(name, value, given string) (string, error) {
	seen, err := keys.KindOf(value)
	switch {
	case err != nil:
		return "", fmt.Errorf("%w. Nothing changed", err)
	case given != "" && seen != "" && given != seen:
		return "", fmt.Errorf("this looks like a key for %s, not for %s. Nothing changed", keys.KindName(seen), keys.KindName(given))
	case given != "":
		return given, nil
	case seen != "":
		return seen, nil
	case !a.interactive():
		return "", fmt.Errorf("kingo-pod cannot tell what this key is for. Say it: kp keys add %q --kind <what>, for example --kind naver", name)
	}
	return a.askText("What is the key for? Type one word, for example naver or openai.", "", keys.CheckKind)
}

// saveKey checks a key with its provider, where kingo can, and keeps it; a
// key the provider does not accept is not kept.
func (a *App) saveKey(ctx context.Context, f *keys.File, checks keys.Checks, k keys.Key, existed bool) error {
	if err := foreignSeal(f); err != nil { // every save of a key comes here, keysRemove or touchID
		return err
	}
	if err := f.Accepts(k); err != nil {
		return err
	}
	// the disk's check next to the key's, which may take seconds
	// (PowerShell under WSL), so the student waits once
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	disk := make(chan diskState, 1)
	go func() { disk <- a.disk(ctx) }()
	credit, cerr := a.checkKey(ctx, f, k, checks, 10*time.Second)
	if errors.Is(cerr, keys.ErrRejected) {
		return fmt.Errorf("%s does not accept this key. Nothing changed. Copy all of the key and try again", keys.KindName(k.Kind))
	}
	if err := f.Put(k); err != nil {
		return err
	}
	if err := f.Save(a.Places.KeysFile()); err != nil {
		return err
	}
	checks.Save(a.checksFile())
	fmt.Fprintf(a.Out, "✓ kingo-pod saved your %s key %q (%s).\n", keys.KindName(k.Kind), k.Name, keys.Mask(k.Value))
	switch {
	case cerr == nil && credit.Known:
		fmt.Fprintf(a.Out, "  It has %s.\n", credit)
	case cerr == nil:
		fmt.Fprintf(a.Out, "  %s accepts it.\n", keys.KindName(k.Kind))
	case errors.Is(cerr, errUnchecked):
		fmt.Fprintf(a.Out, "  kingo-pod cannot ask %s whether the key works. It keeps the key as you gave it.\n", k.Kind)
	case errors.Is(cerr, keys.ErrOffline):
		fmt.Fprintf(a.Out, "! kingo-pod could not reach %s. It checks the key at your next start.\n", keys.KindName(k.Kind))
	case errors.Is(cerr, keys.ErrWorkspace):
		fmt.Fprintf(a.Out, "! %v.\n", cerr)
	default:
		fmt.Fprintf(a.Out, "! kingo-pod could not check the key. The error was: %v.\n", cerr)
	}
	if k.Kind == "anthropic" {
		// Frank, 30 Nov: "ja". Unlike the course's OpenRouter keys, which
		// require zero data retention: Anthropic deletes API inputs and
		// outputs within 30 days (privacy.claude.com, article 7996866,
		// "Standard Retention Timeframe"); zero retention only by contract.
		fmt.Fprintln(a.Out, "  Anthropic keeps what your agent sends with this key for up to 30 days.")
	}
	if !existed {
		a.offerProjects(f, k)
	}
	a.diskNote(<-disk)
	return nil
}

// offerProjects lets the student tick the projects that use a new key, once
// there are two of its kind; with one key kingo never asks (Skizze, "Keys
// pro Projekt").
func (a *App) offerProjects(f *keys.File, k keys.Key) {
	l, err := a.loadProjects()
	if len(f.OfKind(k.Kind)) < 2 || err != nil || len(l.Projects) == 0 {
		return
	}
	if !a.interactive() {
		fmt.Fprintln(a.Out, "  Your projects keep their keys. To give a project this key, run: kp projects")
		return
	}
	var list []choice
	width := nameWidth(l)
	for _, p := range l.Projects {
		list = append(list, choice{fmt.Sprintf("%-*s %s", width, p.Name, a.short(p.Dir)), p.ID})
	}
	picked, err := a.chooseSome(fmt.Sprintf("Which projects should use %q?  (Space ticks, Enter saves)", k.Name), list, nil)
	if err != nil || len(picked) == 0 {
		return
	}
	for _, id := range picked {
		giveKey(l.ByID(id), k)
	}
	if err := a.saveProjects(l); err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not save your projects: %v\n", err)
		return
	}
	fmt.Fprintf(a.Out, "✓ %d of your projects use %q now.\n", len(picked), k.Name)
}

func (a *App) keysCheck(ctx context.Context, name string) error {
	f, checks, err := a.loadKeys()
	if err != nil {
		return err
	}
	list := f.Keys
	if name != "" {
		k, ok := f.Find(name)
		if !ok {
			return a.noKey(f, name)
		}
		list = []keys.Key{k}
	}
	if len(list) == 0 {
		fmt.Fprintln(a.Out, "You have no keys yet. Add one: "+addCourseKey)
		return nil
	}
	failed := false
	for _, k := range list {
		credit, err := a.checkKey(ctx, f, k, checks, 10*time.Second)
		switch {
		case err == nil && !credit.Known:
			fmt.Fprintf(a.Out, "✓ %s accepts your key %q.\n", keys.KindName(k.Kind), k.Name)
		case err == nil && credit.Low():
			fmt.Fprintf(a.Out, "! Your key %q has only %s.\n", k.Name, credit)
		case err == nil:
			fmt.Fprintf(a.Out, "✓ Your key %q has %s.\n", k.Name, credit)
		case errors.Is(err, errUnchecked):
			fmt.Fprintf(a.Out, "· kingo-pod cannot ask %s whether your key %q works.\n", k.Kind, k.Name)
		case errors.Is(err, keys.ErrRejected):
			failed = true
			fmt.Fprintf(a.Out, "✗ %s does not accept your key %q. Replace it: kp keys add %q --replace\n", keys.KindName(k.Kind), k.Name, k.Name)
		case errors.Is(err, keys.ErrOffline):
			fmt.Fprintf(a.Out, "! kingo-pod got no answer from %s about your key %q. Is this laptop online?\n", keys.KindName(k.Kind), k.Name)
		case errors.Is(err, keys.ErrWorkspace):
			failed = true
			fmt.Fprintf(a.Out, "✗ kingo-pod found a problem with your key %q. %v.\n", k.Name, err)
		default:
			failed = true
			fmt.Fprintf(a.Out, "✗ kingo-pod could not check your key %q. The error was: %v.\n", k.Name, err)
		}
	}
	checks.Save(a.checksFile())
	if failed {
		return errors.New("a key does not work")
	}
	return nil
}

func (a *App) keysRemove(name string, yes bool) error {
	f, checks, err := a.loadKeys()
	if err != nil {
		return err
	}
	k, ok := f.Find(name)
	if !ok {
		return a.noKey(f, name)
	}
	if !yes {
		if !a.interactive() {
			return fmt.Errorf("kingo-pod asks before it removes a key. To remove %q without the question, run: kp keys remove %q --yes", k.Name, k.Name)
		}
		sure, err := a.confirm(fmt.Sprintf("Remove your key %q (%s)?", k.Name, k.Masked()))
		if err != nil {
			return err
		}
		if !sure {
			fmt.Fprintln(a.Out, "Nothing changed.")
			return nil
		}
	}
	if err := foreignSeal(f); err != nil {
		return err
	}
	f.Remove(k.Name)
	if err := f.Save(a.Places.KeysFile()); err != nil {
		return err
	}
	delete(checks, k.ID())
	checks.Save(a.checksFile())
	a.forgetModel(k)
	fmt.Fprintf(a.Out, "✓ kingo-pod removed your key %q.\n", k.Name)
	return nil
}

// keysGet prints one key and nothing else. nono runs it outside the
// sandbox (cmd://) and puts the key into the agent's requests. When Touch
// ID guards the key, the kp that started the agent holds the opened file
// key (keys.Session), and nono's environment names that session. Without
// one, kp keys get opens no sealed key: Touch ID would ask in the middle
// of a session, from nono's command, which nono ends after 5 seconds.
func (a *App) keysGet(name string) error {
	value, err := keys.Fetch(a.Getenv, keys.ID(name))
	if errors.Is(err, keys.ErrNoSession) {
		f, ferr := keys.Load(a.Places.KeysFile())
		if ferr != nil {
			return ferr
		}
		k, ok := f.Find(name)
		switch {
		case !ok:
			return fmt.Errorf("there is no key named %q", name)
		case k.IsSealed():
			return fmt.Errorf("Touch ID guards your key %q, and kp gives it to an agent only while it runs one. Start the agent again", k.Name)
		}
		value, err = k.Value, nil
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(a.Out, value)
	return err
}

func (a *App) noKey(f *keys.File, name string) error {
	if len(f.Keys) == 0 {
		return fmt.Errorf("you have no key %q, and no keys yet. Add one: kp keys add %q", name, name)
	}
	return fmt.Errorf("you have no key %q. See your keys: kp keys", name)
}

// writeKeys prints the list, without the keys themselves, with the model
// of each OpenRouter key (ms).
func (a *App) writeKeys(w io.Writer, f *keys.File, checks keys.Checks, ms *models) {
	if len(f.Keys) == 0 {
		fmt.Fprintln(w, "You have no keys yet. Add one: "+addCourseKey)
		return
	}
	if f.Seal != nil {
		fmt.Fprintln(w, "Your keys (Touch ID guards them)")
	} else {
		fmt.Fprintln(w, "Your keys")
	}
	for _, k := range f.Keys {
		fmt.Fprintf(w, "  %-14s %s\n", k.Name, a.keyLine(k, checks, ms))
	}
}

func (a *App) keyLine(k keys.Key, checks keys.Checks, ms *models) string {
	s := k.Kind + " · " + k.Masked() + " · "
	if m := ms.of(k, nil).words(); m != "" {
		s += m + " · "
	}
	c, ok := checks[k.ID()]
	switch {
	case !slices.Contains(keys.Kinds, k.Kind):
		return s + "kingo-pod does not check this kind"
	case !ok:
		return s + "not checked yet"
	}
	return s + a.checkSays(k, c)
}

// checkSays is what the last check of k found, and when: the credit, or
// whether its provider accepts it.
func (a *App) checkSays(k keys.Key, c keys.Check) string {
	at := " (checked " + when(c.Checked, a.Now()) + ")"
	switch {
	case c.Rejected:
		return keys.KindName(k.Kind) + " does not accept it" + at
	case !c.Credit.Known:
		return keys.KindName(k.Kind) + " accepts it" + at
	}
	return c.Credit.String() + at
}

// keyActions are what kp keys offers for a key whose model is km: a
// model to choose only for a key of one's own (a course key takes the
// course's, which kp keys shows as a line).
func keyActions(km keyModel) []choice {
	todo := []choice{{"Check it now", "check"}}
	if km.From != noModel && km.From != fromCourse {
		todo = append(todo, choice{fmt.Sprintf("Choose its model (now %s)", km), "model"})
	}
	return append(todo, choice{"Replace it", "replace"}, choice{"Remove it", "remove"})
}

func (a *App) keysMenu(ctx context.Context) error {
	f, checks, err := a.loadKeys()
	if err != nil {
		return err
	}
	ms, err := a.loadModels(nil, nil)
	if err != nil {
		fmt.Fprintf(a.Err, "! %v.\n", err)
	}
	if !a.interactive() {
		a.writeKeys(a.Out, f, checks, ms)
		return nil
	}
	var list []choice
	for _, k := range f.Keys {
		list = append(list, choice{fmt.Sprintf("%-14s %s", k.Name, a.keyLine(k, checks, ms)), k.ID()})
	}
	list = append(list, choice{"+ Add a key", "+"})
	title := "Your keys  (↑ ↓ Enter, Esc to leave)"
	if f.Seal != nil {
		title = "Your keys, which Touch ID guards  (↑ ↓ Enter, Esc to leave)"
	}
	picked, err := a.choose(title, list)
	if err != nil {
		return err
	}
	if picked == "+" {
		suggest := courseKeyName
		if len(f.Keys) > 0 {
			suggest = "my own"
		}
		name, err := a.askText("A short name for the key", suggest, keys.CheckName)
		if err != nil {
			return err
		}
		if name == "" {
			name = suggest
		}
		return a.keysAdd(ctx, name, "", "", false)
	}
	k, _ := f.Find(picked)
	km := ms.of(k, nil)
	if km.From == fromCourse {
		fmt.Fprintf(a.Out, "Its model: %s.\n", km.which())
	}
	what, err := a.choose(fmt.Sprintf("What do you want to do with your key %q?", k.Name), keyActions(km))
	if err != nil {
		return err
	}
	switch what {
	case "check":
		return a.keysCheck(ctx, k.Name)
	case "model":
		return a.keysModel(ctx, k.Name, "")
	case "replace":
		return a.keysAdd(ctx, k.Name, "", "", true)
	default:
		return a.keysRemove(k.Name, false)
	}
}
