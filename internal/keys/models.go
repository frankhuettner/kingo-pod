package keys

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// The model of a key (part 7q; Frank, 6 Dec 2026: "Am Key"): a student
// may choose another OpenRouter model for a key of their own. kp looks it
// up in OpenRouter's list of models, which anyone may read: the request
// carries no key and nothing of the student.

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

// Model is a model as OpenRouter lists it, with what kp keeps of it.
type Model struct {
	ID      string // "openai/gpt-oss-20b"
	Name    string // "OpenAI: gpt-oss-20b"
	Context int    // how many tokens it holds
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
	} `json:"top_provider"`
	Parameters []string `json:"supported_parameters"`
	Endpoints  []string `json:"endpoints"`
}

// LookUpModel asks OpenRouter about the model id and says whether the
// agents can work with it: OpenRouter lists it, it can use tools, the
// agents can reach it, and it holds MinContext tokens. Its context is the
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
		return Model{}, fmt.Errorf("the agents cannot talk with %s through OpenRouter: it serves only %s. Choose another model", m.ID, strings.Join(m.Endpoints, ", "))
	case n < MinContext:
		return Model{}, fmt.Errorf("%s holds only %d tokens, and the agents need at least %d. Choose another model", m.ID, n, MinContext)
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
