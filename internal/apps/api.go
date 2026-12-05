package apps

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// api talks to an app's API on this laptop, in JSON.
type api struct {
	client *http.Client
	base   string      // "http://127.0.0.1:7706"
	header http.Header // sent with every request: the key
	limit  int64       // how much of an answer it reads; 0: 8 MB
	// wait is how long one request may take; 0: 30 seconds. Longer for
	// what grows with the data: a snapshot of Qdrant's.
	wait time.Duration
}

// APIError is an answer of an app that kingo did not want.
type APIError struct {
	Method, Path string
	Status       int
	Said         string // the start of the answer
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("the answer to %s %s was %d %s", e.Method, e.Path, e.Status, http.StatusText(e.Status))
	if e.Said != "" {
		msg += ": " + e.Said
	}
	return msg
}

// unavailable is how long do asks again while an app answers 503: n8n says
// "Database is not ready!" for a moment after its PostgreSQL was made anew,
// though its /healthz/readiness said 200 just before (CI run 46815551971).
// A 503 there comes before n8n does anything, so asking again is safe.
var unavailable = time.Minute

// do sends body as JSON (nil: nothing) and reads the answer into out (nil:
// skipped). Any answer but 2xx is an *APIError. path holds no secret, so
// errors may show it.
func (p api) do(ctx context.Context, method, path string, body, out any) error {
	var err error
	poll(ctx, unavailable, func() bool {
		err = p.once(ctx, method, path, body, out)
		return status(err) != http.StatusServiceUnavailable
	})
	return err
}

// request sends body as JSON (nil: nothing), with p's header.
func (p api) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, r)
	if err != nil {
		return nil, err
	}
	for k, v := range p.header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return p.client.Do(req)
}

// download writes what GET path answers to w, however long: a snapshot of
// Qdrant's. Any answer but 200 is an *APIError.
func (p api) download(ctx context.Context, path string, w io.Writer) error {
	resp, err := p.request(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &APIError{Method: "GET", Path: path, Status: resp.StatusCode}
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// once is one request of do.
func (p api) once(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(p.wait, 30*time.Second))
	defer cancel()
	resp, err := p.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	limit := cmp.Or(p.limit, 8<<20)
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("the answer to %s %s has more than %d MB", method, path, limit>>20)
	}
	if resp.StatusCode/100 != 2 {
		said := strings.Join(strings.Fields(string(data)), " ")
		if len(said) > 200 {
			said = said[:200] + " …"
		}
		return &APIError{Method: method, Path: path, Status: resp.StatusCode, Said: said}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("kingo-pod cannot read the answer to %s %s: %w", method, path, err)
	}
	return nil
}

// objects are the JSON objects anywhere in v that have each of the fields
// as text, with just those fields: an answer's list, however wrapped.
func objects(v any, fields ...string) []map[string]string {
	var out []map[string]string
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			out = append(out, objects(e, fields...)...)
		}
	case map[string]any:
		o := map[string]string{}
		for _, f := range fields {
			if s, ok := v[f].(string); ok {
				o[f] = s
			}
		}
		if len(o) == len(fields) {
			return append(out, o)
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			out = append(out, objects(v[k], fields...)...)
		}
	}
	return out
}

// header is the one header line name: value.
func header(name, value string) http.Header {
	h := http.Header{}
	h.Set(name, value)
	return h
}

// appAPI is the API of the app app on this laptop, sending h.
func (m *Manager) appAPI(c Course, app string, h http.Header) api {
	a, _ := Lookup(app)
	return api{client: m.HTTP, base: c.LocalURL(a), header: h}
}

// kingoAPI is the API of n8n or Langflow with kingo's key in sec.
func (m *Manager) kingoAPI(c Course, app string, sec Secrets) api {
	if app == "langflow" {
		return m.appAPI(c, app, header("X-Api-Key", sec.Langflow.APIKey))
	}
	return m.appAPI(c, app, header("X-N8N-API-KEY", sec.N8n.KingoKey))
}

// itemAPI is kingo's API of n8n or Langflow, with the key the secrets file
// holds now, reading answers as long as all the workflows or flows.
func (m *Manager) itemAPI(c Course, app string) (api, error) {
	sec, err := LoadSecrets(m.Secrets)
	if err != nil {
		return api{}, err
	}
	key := m.kingoAPI(c, app, sec)
	key.limit = MaxItems
	return key, nil
}

// status is the status of err: that of an *APIError, else 0.
func status(err error) int {
	if e, ok := err.(*APIError); ok {
		return e.Status
	}
	return 0
}

// keyGone reports whether an app refused a key with err: 401 or 403. Any
// other error says nothing of the key, which then stays.
func keyGone(err error) bool {
	s := status(err)
	return s == http.StatusUnauthorized || s == http.StatusForbidden
}

// sumOf is the sum of what kingo puts into an app, to see whether it
// changed since.
func sumOf(v ...any) string {
	data, _ := json.Marshal(v) // maps marshal in key order
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:8])
}
