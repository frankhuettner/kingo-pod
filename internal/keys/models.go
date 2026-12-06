package keys

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"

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

// MinContext is the fewest tokens a model must hold for the agents: Claude
// Code's own instructions and tools take about 16000 before the first
// question (kingo 1.4, hw3 step 7: 15.8k).
const MinContext = 32000

// MaxContext is the most tokens kingo-pod lets an agent's session hold
// before the agent compacts it, whatever the model holds: as with
// kingo-pod's own model, GLM, which holds more (kingo 1.4: "makes Claude
// Code compact a long session at 200k").
const MaxContext = 200_000

// MinOutput is the fewest tokens a model must write in one answer: OpenCode
// asks for up to 32000 from a model it knows no limit of (2.4.3,
// schema/src/model.ts, Model.Info.default: limit output 32_000), so kp
// gives OpenCode no limit of its own for the answer.
const MinOutput = 32000

// Model is a model as OpenRouter lists it, with what kp keeps of it.
type Model struct {
	ID      string `toml:"model"`   // "openai/gpt-oss-20b"
	Name    string `toml:"name"`    // "OpenAI: gpt-oss-20b"
	Context int    `toml:"context"` // how many tokens it holds
}

// agentEndpoints are the ways the agents reach a model through OpenRouter,
// as its entry names them ("endpoints"): Claude Code takes Anthropic's
// Messages API, OpenCode the chat API (OpenCode 2.4.3,
// packages/ai/src/providers/openrouter.ts: /chat/completions).
var agentEndpoints = []string{"/api/v1/messages", "/api/v1/chat/completions"}

// ErrUnknownModel means OpenRouter lists no model of that ID.
var ErrUnknownModel = errors.New("OpenRouter has no model of this ID")

// CheckModel says whether id can name a model, as OpenRouter writes them
// ("openai/gpt-oss-20b", "z-ai/glm-5.3-flash:tee"): its maker, a slash
// and its name, in letters, digits and . _ : @ -, at most 100 characters.
// It goes into JSON and into the agents' environment (kingo 1.4,
// claude_key_model_ok).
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

// LookUpModel asks OpenRouter about the model id and says whether the
// agents can work with it: OpenRouter lists it, it can use tools, both
// agents can reach it, it holds MinContext tokens and writes MinOutput in
// one answer, where OpenRouter says how many. Its context is the
// smaller of the model's and its top provider's, where OpenRouter names
// both.
func LookUpModel(ctx context.Context, client *http.Client, url, id string) (Model, error) {
	if err := CheckModel(id); err != nil {
		return Model{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Model{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Model{}, fmt.Errorf("%w: %v", ErrOffline, errors.Unwrap(err))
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
			if _, err := m.forAgents(); err == nil {
				ids = append(ids, m.ID)
			}
		}
		if like := closest(id, ids, 3); len(like) > 0 {
			return Model{}, fmt.Errorf("%w: %s. Did you mean %s?", ErrUnknownModel, id, strings.Join(like, ", "))
		}
		return Model{}, fmt.Errorf("%w: %s. Copy the ID from openrouter.ai/models", ErrUnknownModel, id)
	}
	return list.Data[i].forAgents()
}

// forAgents is m, if the agents can work with it.
func (m listedModel) forAgents() (Model, error) {
	n := m.Context
	if tp := m.TopProvider.Context; tp > 0 && (n == 0 || tp < n) {
		n = tp
	}
	switch {
	case !slices.Contains(m.Parameters, "tools"):
		return Model{}, fmt.Errorf("%s cannot use tools, and the agents work with tools. Choose another model", m.ID)
	case len(m.Endpoints) > 0 && slices.ContainsFunc(agentEndpoints, func(e string) bool { return !slices.Contains(m.Endpoints, e) }):
		// one key serves both agents
		return Model{}, fmt.Errorf("the agents cannot talk with %s through OpenRouter: kpc and kpo both need %s, and it serves only %s. Choose another model",
			m.ID, strings.Join(agentEndpoints, " and "), strings.Join(m.Endpoints, ", "))
	case n < MinContext:
		return Model{}, fmt.Errorf("%s holds only %d tokens, and the agents need at least %d. Choose another model", m.ID, n, MinContext)
	case m.TopProvider.Output > 0 && m.TopProvider.Output < MinOutput:
		return Model{}, fmt.Errorf("%s writes at most %d tokens in one answer, and the agents may ask for %d. Choose another model", m.ID, m.TopProvider.Output, MinOutput)
	}
	return Model{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Context: n}, nil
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
		return nil, fmt.Errorf("there is a mistake in %s: %w. Correct it, or delete the file: then your keys take the course's model", path, err)
	}
	for id, m := range f.Keys {
		if err := CheckModel(m.ID); err != nil || m.Context < MinContext {
			return nil, fmt.Errorf("%s names no model kingo-pod can use for the key %s. Correct it, or choose again: kp keys model %s <ID>", path, id, id)
		}
	}
	if f.Keys == nil {
		f.Keys = Choices{}
	}
	return f.Keys, nil
}

// ChangeChoices changes the choices at path in one step: under the lock
// in lockFile it reads them, lets change change them, and writes them,
// readable by the user only. keys.toml stays as it is.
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
	change(c)
	body, err := toml.Marshal(choicesFile{c})
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(choicesHeader), body...), 0o600, 0o700)
}
