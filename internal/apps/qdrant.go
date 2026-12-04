package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// Qdrant, the course's database of vectors (plan of step 6, part 6d): on
// 127.0.0.1 only, with a key of its own, without the statistics it sends
// to telemetry.qdrant.io by itself. n8n gets a credential for it, Langflow
// two variables, the agent its address and key. A backup keeps each
// collection as a snapshot of Qdrant's.
func init() {
	appHooks["qdrant"] = hooks{
		env: func(r runCtx) map[string]string {
			return map[string]string{
				"QDRANT__SERVICE__API_KEY": r.sec.Get("qdrant", "api-key"),
				// "Qdrant collects anonymized usage statistics … every hour"
				// (Qdrant Docs, "Telemetry")
				"QDRANT__TELEMETRY_DISABLED": "true",
			}
		},
		agent: func(c Course, a App, sec Secrets) map[string]string {
			key := sec.Get("qdrant", "api-key")
			if key == "" {
				return nil
			}
			return map[string]string{"QDRANT_URL": fmt.Sprintf("http://127.0.0.1:%d", c.HostPort(a)), "QDRANT_API_KEY": key}
		},
		// n8n's Qdrant nodes want the address with its port (n8n Docs,
		// "Qdrant credentials")
		credentials: func(c Course, sec Secrets) []n8nCredential {
			return []n8nCredential{{Name: "qdrant", Type: "qdrantApi", Data: map[string]any{
				"qdrantUrl": qdrantURL(c), "apiKey": sec.Get("qdrant", "api-key"),
			}}}
		},
		// for the fields URL and Qdrant API Key of Langflow's component
		// Qdrant
		variables: func(c Course, sec Secrets) []langflowVariable {
			return []langflowVariable{
				{Name: "qdrant_url", Value: qdrantURL(c), Type: "Generic"},
				{Name: "qdrant", Value: sec.Get("qdrant", "api-key"), Type: "Credential"},
			}
		},
		backUp:  backUpQdrant,
		restore: restoreQdrant,
		// its dashboard asks for the key
		login: func(sec Secrets) [][2]string {
			if key := sec.Get("qdrant", "api-key"); key != "" {
				return [][2]string{{"API key", key}}
			}
			return nil
		},
	}
}

// qdrantURL is Qdrant's address in the course's network, for n8n and
// Langflow.
func qdrantURL(c Course) string { return "http://" + c.Container("qdrant") + ":6333" }

// qdrantAPI is Qdrant's API on this laptop, with its key.
func (m *Manager) qdrantAPI(c Course, sec Secrets) api {
	return m.appAPI(c, "qdrant", header("api-key", sec.Get("qdrant", "api-key")))
}

// qdrantCollections are the names of Qdrant's collections, sorted.
func qdrantCollections(ctx context.Context, key api) ([]string, error) {
	var out struct {
		Result struct {
			Collections []struct {
				Name string `json:"name"`
			} `json:"collections"`
		} `json:"result"`
	}
	if err := key.do(ctx, "GET", "/collections", nil, &out); err != nil {
		return nil, err
	}
	var names []string
	for _, c := range out.Result.Collections {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	return names, nil
}

// qdrantSum is the sum of what the collection name holds: its settings and
// its points with their vectors and payloads. A snapshot's own bytes
// differ each time (plan of step 6, part 6d).
func qdrantSum(ctx context.Context, key api, name string) (string, error) {
	path := "/collections/" + url.PathEscape(name)
	var info struct {
		Result struct {
			Config json.RawMessage `json:"config"`
		} `json:"result"`
	}
	if err := key.do(ctx, "GET", path, nil, &info); err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write(info.Result.Config)
	var offset any // the first page: none
	for {
		var page struct {
			Result struct {
				Points []json.RawMessage `json:"points"`
				Next   any               `json:"next_page_offset"`
			} `json:"result"`
		}
		// 100 points a page: with 1536 dimensions about 1.5 MB
		body := map[string]any{"limit": 100, "with_payload": true, "with_vector": true, "offset": offset}
		if err := key.do(ctx, "POST", path+"/points/scroll", body, &page); err != nil {
			return "", err
		}
		for _, p := range page.Result.Points {
			h.Write([]byte{'\n'})
			h.Write(p)
		}
		if page.Result.Next == nil {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		offset = page.Result.Next
	}
}

// backUpQdrant keeps each of Qdrant's collections: a snapshot of it, made
// only when its sum is new.
func backUpQdrant(ctx context.Context, m *Manager, c Course, sec Secrets, put func(name, sum string, write func(io.Writer) error) error) error {
	key := m.qdrantAPI(c, sec)
	names, err := qdrantCollections(ctx, key)
	if err != nil {
		return err
	}
	for _, name := range names {
		sum, err := qdrantSum(ctx, key, name)
		if err != nil {
			return err
		}
		if err := put(name, sum, func(w io.Writer) error { return qdrantSnapshot(ctx, m, key, name, w) }); err != nil {
			return err
		}
	}
	return nil
}

// qdrantSnapshot writes a new snapshot of the collection name to w, and
// deletes it in Qdrant then.
func qdrantSnapshot(ctx context.Context, m *Manager, key api, name string, w io.Writer) error {
	path := "/collections/" + url.PathEscape(name) + "/snapshots"
	var made struct {
		Result struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := key.do(ctx, "POST", path+"?wait=true", nil, &made); err != nil {
		return err
	}
	file := path + "/" + url.PathEscape(made.Result.Name)
	defer key.do(context.WithoutCancel(ctx), "DELETE", file, nil, nil)
	req, err := http.NewRequestWithContext(ctx, "GET", key.base+file, nil)
	if err != nil {
		return err
	}
	for k, v := range key.header {
		req.Header[k] = v
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &APIError{Method: "GET", Path: file, Status: resp.StatusCode}
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// restoreQdrant makes Qdrant's collections those of files: each from its
// snapshot, which kingo-pod copies into the container for Qdrant to read;
// the others go.
func restoreQdrant(ctx context.Context, m *Manager, c Course, sec Secrets, files map[string]string) error {
	key := m.qdrantAPI(c, sec)
	have, err := qdrantCollections(ctx, key)
	if err != nil {
		return err
	}
	name := c.Container("qdrant")
	for i, coll := range slices.Sorted(maps.Keys(files)) {
		// Qdrant's own folder for snapshots, in the container, not in the
		// volume
		inside := "/qdrant/snapshots/kingo-pod-" + strconv.Itoa(i) + ".snapshot"
		if _, err := output(ctx, m.Podman, nil, "cp", files[coll], name+":"+inside); err != nil {
			return fmt.Errorf("the collection %s did not go into Qdrant: %w", coll, err)
		}
		err := key.do(ctx, "PUT", "/collections/"+url.PathEscape(coll)+"/snapshots/recover?wait=true",
			map[string]string{"location": "file://" + inside, "priority": "snapshot"}, nil)
		output(context.WithoutCancel(ctx), m.Podman, nil, "exec", name, "rm", "-f", inside)
		if err != nil {
			return fmt.Errorf("the collection %s did not go back into Qdrant: %w", coll, err)
		}
	}
	for _, coll := range have {
		if _, ok := files[coll]; ok {
			continue
		}
		if err := key.do(ctx, "DELETE", "/collections/"+url.PathEscape(coll)+"?wait=true", nil, nil); err != nil {
			return fmt.Errorf("the collection %s did not go: %w", coll, err)
		}
	}
	return nil
}
