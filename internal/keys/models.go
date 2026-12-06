package keys

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// The model of a key (part 7q; Frank, 6 Dec 2026: "Am Key"): a student
// may choose another OpenRouter model for a key of their own. kp looks it
// up in OpenRouter's list of models, which anyone may read: the request
// carries no key and nothing of the student. The choices live in
// models.toml beside keys.toml, not in it: an older kp reads keys.toml
// with DisallowUnknownFields and would read no key at all (see Stamp).

// OpenRouterModelsURL lists OpenRouter's models (openrouter.ai/openapi.json,
// GET /models: "Lists the models available to the caller with their
// pricing, context length, modalities, and supported parameters"; without
// offset and limit, the whole list).
const OpenRouterModelsURL = "https://openrouter.ai/api/v1/models"

// The tokens a model must hold for the agents: at least MinContext, so
// that Claude Code always takes kp's window for compacting
// (CLAUDE_CODE_AUTO_COMPACT_WINDOW counts from 100000, kingo 1.4,
// claude_key_window) and a long session never outgrows a small model
// (final code review of 7q); at most maxContext, as kingo 1.4 took it
// (claude_key_context_ok).
const (
	MinContext = 100_000
	maxContext = 10_000_000
)

// ZDREndpointsURL lists the endpoints of OpenRouter's models that keep
// nothing of what they get (openrouter.ai/docs/guides/features/zdr:
// "this list is also available programmatically via
// https://openrouter.ai/api/v1/endpoints/zdr"), for anyone. It includes
// endpoints with Safety Retention, "used only if you allow Safety
// Retention" (safety_retention).
const ZDREndpointsURL = "https://openrouter.ai/api/v1/endpoints/zdr"

// MinOutput is the fewest tokens a model must write in one answer: OpenCode
// asks for up to 32000 from a model it knows no limit of (2.4.3,
// schema/src/model.ts, Model.Info.default: limit output 32_000), so kp
// gives OpenCode no limit of its own for the answer.
const MinOutput = 32000

// Model is a model as OpenRouter lists it, with what kp keeps of it; the
// zero Model is kingo-pod's own.
type Model struct {
	ID      string `toml:"model"`   // "openai/gpt-oss-20b"
	Name    string `toml:"name"`    // "OpenAI: gpt-oss-20b"
	Context int    `toml:"context"` // how many tokens it holds
}

// Check says whether m can be a model of the agents: an ID as OpenRouter
// writes them ("openai/gpt-oss-20b", "z-ai/glm-5.3-flash:tee"), its maker,
// a slash and its name, in letters, digits and . _ : @ -, at most 100
// characters, as it goes into JSON and into the agents' environment
// (kingo 1.4, claude_key_model_ok); and a context from MinContext to
// maxContext.
func (m Model) Check() error {
	if err := CheckModel(m.ID); err != nil {
		return err
	}
	if m.Context < MinContext || m.Context > maxContext {
		return fmt.Errorf("the context of the model %s must be between %d and %d tokens, not %d", m.ID, MinContext, maxContext, m.Context)
	}
	return nil
}

// CheckModel says whether id can be the ID of a model (Check).
func CheckModel(id string) error {
	ok := len(id) <= 100 && strings.Count(id, "/") == 1 && !strings.HasPrefix(id, "/") && !strings.HasSuffix(id, "/") && !strings.HasPrefix(id, "-")
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:/@-", r)) {
			ok = false
		}
	}
	if ok {
		return nil
	}
	return fmt.Errorf("%q is not the ID of a model. Copy it from openrouter.ai/models, with its maker first, such as anthropic/claude-sonnet-5.5", id)
}

// agentEndpoints are the ways the agents reach a model through OpenRouter,
// as its entry names them ("endpoints"): Claude Code takes Anthropic's
// Messages API, OpenCode the chat API (OpenCode 2.4.3,
// packages/ai/src/providers/openrouter.ts: /chat/completions).
var agentEndpoints = []string{"/api/v1/messages", "/api/v1/chat/completions"}

// errUnknownModel means OpenRouter lists no model of that ID.
var errUnknownModel = errors.New("OpenRouter has no model of this ID")

// listedModel holds the fields of an entry in OpenRouter's list that kp
// reads.
type listedModel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Context     int    `json:"context_length"`
	TopProvider struct {
		Context int `json:"context_length"`
		Output  int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Parameters []string `json:"supported_parameters"`
	Endpoints  []string `json:"endpoints"`
}

// context is how many tokens m holds: the smaller of the model's and its
// top provider's, where OpenRouter names both.
func (m listedModel) context() int {
	if tp := m.TopProvider.Context; tp > 0 && (m.Context == 0 || tp < m.Context) {
		return tp
	}
	return m.Context
}

// reachable reports whether both agents reach m; an entry that names no
// endpoints counts as reachable.
func (m listedModel) reachable() bool {
	return len(m.Endpoints) == 0 || !slices.ContainsFunc(agentEndpoints, func(e string) bool { return !slices.Contains(m.Endpoints, e) })
}

// shortAnswers reports whether m writes fewer than MinOutput tokens in one
// answer, where OpenRouter says how many.
func (m listedModel) shortAnswers() bool {
	return m.TopProvider.Output > 0 && m.TopProvider.Output < MinOutput
}

// fits reports whether the agents can work with m.
func (m listedModel) fits() bool {
	return slices.Contains(m.Parameters, "tools") && m.reachable() && m.context() >= MinContext && !m.shortAnswers()
}

// LookUpModel asks OpenRouter about the model id, for at most 30 seconds
// (the whole list, about 1 MB), and says whether the agents can work with
// it: OpenRouter lists it, it can use tools, both agents can reach it, it
// holds MinContext tokens and writes MinOutput in one answer.
func LookUpModel(ctx context.Context, client *http.Client, url, id string) (Model, error) {
	if err := CheckModel(id); err != nil {
		return Model{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := get(ctx, client, url)
	if err != nil {
		return Model{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Model{}, fmt.Errorf("OpenRouter answered with the error %d", resp.StatusCode)
	}
	var list struct {
		Data []listedModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&list); err != nil {
		return Model{}, fmt.Errorf("OpenRouter's list of models is not what kingo-pod expects: %w", err)
	}
	i := slices.IndexFunc(list.Data, func(m listedModel) bool { return m.ID == id })
	if i < 0 {
		var ids []string // the models the agents could take
		for _, m := range list.Data {
			if m.fits() {
				ids = append(ids, m.ID)
			}
		}
		if like := closest(id, ids, 3); len(like) > 0 {
			return Model{}, fmt.Errorf("%w: %s. Did you mean %s?", errUnknownModel, id, strings.Join(like, ", "))
		}
		return Model{}, fmt.Errorf("%w: %s. Copy the ID from openrouter.ai/models", errUnknownModel, id)
	}
	m := list.Data[i]
	switch {
	case !slices.Contains(m.Parameters, "tools"):
		return Model{}, fmt.Errorf("%s cannot use tools, and the agents work with tools. Choose another model", id)
	case !m.reachable(): // one key serves both agents
		return Model{}, fmt.Errorf("the agents cannot talk with %s through OpenRouter: kpc and kpo both need %s, and it serves only %s. Choose another model",
			id, strings.Join(agentEndpoints, " and "), strings.Join(m.Endpoints, ", "))
	case m.context() < MinContext:
		return Model{}, fmt.Errorf("%s holds only %d tokens, and the agents need at least %d. Choose another model", id, m.context(), MinContext)
	case m.shortAnswers():
		return Model{}, fmt.Errorf("%s writes at most %d tokens in one answer, and the agents may ask for %d. Choose another model", id, m.TopProvider.Output, MinOutput)
	}
	return Model{ID: id, Name: cmp.Or(m.Name, id), Context: m.context()}, nil
}

// KeepsNothing reports whether OpenRouter has an endpoint for the model
// id that keeps nothing of what it gets, without Safety Retention, and
// takes tools: there a key that enforces zero data retention (a course's)
// can send the agents' requests. At most 30 seconds.
func KeepsNothing(ctx context.Context, client *http.Client, url, id string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := get(ctx, client, url)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("OpenRouter answered with the error %d", resp.StatusCode)
	}
	var list struct {
		Data []struct {
			Model      string   `json:"model_id"`
			Safety     bool     `json:"safety_retention"`
			Parameters []string `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&list); err != nil {
		return false, fmt.Errorf("OpenRouter's list of endpoints without data retention is not what kingo-pod expects: %w", err)
	}
	for _, e := range list.Data {
		if e.Model == id && !e.Safety && slices.Contains(e.Parameters, "tools") {
			return true, nil
		}
	}
	return false, nil
}

// closest are up to n of ids that differ least from id, by the letters to
// change; none that differs in more than a third of its letters.
func closest(id string, ids []string, n int) []string {
	type near struct {
		id   string
		dist int
	}
	var all []near
	for _, other := range ids {
		if d := distance(id, other); d <= max(2, len(id)/3) {
			all = append(all, near{other, d})
		}
	}
	slices.SortStableFunc(all, func(a, b near) int { return cmp.Compare(a.dist, b.dist) })
	var out []string
	for _, x := range all[:min(len(all), n)] {
		out = append(out, x.id)
	}
	return out
}

// distance is how many letters to add, remove or change to make a into b
// (Levenshtein).
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			change := prev[j-1]
			if a[i-1] != b[j-1] {
				change++
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, change)
		}
		prev = cur
	}
	return prev[len(b)]
}

// Choices are the models the student chose for their OpenRouter keys, by
// the key's ID (Key.ID): models.toml, in kp's config folder beside
// keys.toml, where the sandbox can neither read nor write, so no agent
// changes the model or what it costs. A key without an entry takes the
// course's model, or kingo-pod's.
type Choices map[string]Model

type choicesFile struct {
	Keys Choices `toml:"key"`
}

const choicesHeader = "# The models of your OpenRouter keys, by the key's name. kingo-pod writes this file.\n# Change them with: kp keys model <name> <ID>\n\n"

// LoadChoices reads models.toml at path; a missing file means no choices.
// Unknown fields stay unread, so that a later kp may add some.
func LoadChoices(path string) (Choices, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Choices{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f choicesFile
	if err := toml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("there is a mistake in it: %w", err)
	}
	for id, m := range f.Keys {
		if m.Check() != nil {
			return nil, fmt.Errorf("it names no model kingo-pod can use for the key %s", id)
		}
	}
	if f.Keys == nil {
		f.Keys = Choices{}
	}
	return f.Keys, nil
}

// ChangeChoices changes the choices at path in one step: under the lock
// in lockFile it reads them, lets change change them, and writes them,
// readable by the user only, unless nothing changed. keys.toml stays as
// it is.
func ChangeChoices(path, lockFile string, change func(Choices)) error {
	unlock, err := fsx.Lock(lockFile)
	if err != nil {
		return err
	}
	defer unlock()
	c, err := LoadChoices(path)
	if err != nil {
		return err
	}
	was := maps.Clone(c)
	if change(c); maps.Equal(was, c) {
		return nil
	}
	body, err := toml.Marshal(choicesFile{c})
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(choicesHeader), body...), 0o600, 0o700)
}
