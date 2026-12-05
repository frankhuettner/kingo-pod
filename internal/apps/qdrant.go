package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"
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
			return map[string]string{"QDRANT_URL": c.LocalURL(a), "QDRANT_API_KEY": key}
		},
		// n8n's Qdrant nodes want the address with its port (n8n Docs,
		// "Qdrant credentials")
		credentials: func(c Course, sec Secrets) []n8nCredential {
			return []n8nCredential{{Name: CredQdrant, Type: "qdrantApi", Data: map[string]any{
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
		snapshots: &snapshots{backUp: backUpQdrant, restore: restoreQdrant},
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
func qdrantURL(c Course) string {
	a, _ := Lookup("qdrant")
	return c.NetworkURL(a)
}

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

// qdrantPage is how many points qdrantSum asks for at once.
var qdrantPage = 10000

// qdrantSum is the sum of what the collection name holds: its settings,
// and the id and version of each point, which a change of the point's
// vector or payload raises (Qdrant's API: ScoredPoint.version). Without
// the vectors, which can be large (an efficiency review of step 6), and
// without the snapshot's own bytes, which differ each time. The points in
// the order of their ids, whatever order the pages came in; when the pages
// missed one (fewer than Qdrant counts), the sum is one of its own, so
// that a snapshot is made (code review of step 6).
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
	var count struct {
		Result struct {
			Count int `json:"count"`
		} `json:"result"`
	}
	if err := key.do(ctx, "POST", path+"/points/count", map[string]any{"exact": true}, &count); err != nil {
		return "", err
	}
	versions := map[string]int64{}
	for offset := 0; ; offset += qdrantPage {
		var answer struct {
			Result struct {
				Points []struct {
					ID      any   `json:"id"`
					Version int64 `json:"version"`
				} `json:"points"`
			} `json:"result"`
		}
		// a query without a query: the points by their ids
		body := map[string]any{"limit": qdrantPage, "offset": offset, "with_payload": false, "with_vector": false}
		if err := key.do(ctx, "POST", path+"/points/query", body, &answer); err != nil {
			return "", err
		}
		for _, p := range answer.Result.Points {
			versions[fmt.Sprint(p.ID)] = p.Version
		}
		if len(answer.Result.Points) < qdrantPage {
			break
		}
	}
	h := sha256.New()
	h.Write(info.Result.Config)
	if len(versions) != count.Result.Count {
		fmt.Fprintf(h, "\nmissed points at %s", time.Now())
	}
	for _, id := range slices.Sorted(maps.Keys(versions)) {
		fmt.Fprintf(h, "\n%s %d", id, versions[id])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// qdrantSlow is how long a snapshot may take to be made or to go back
// into Qdrant: it grows with the collection.
const qdrantSlow = 30 * time.Minute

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
	slow := key
	slow.wait = qdrantSlow
	if err := slow.do(ctx, "POST", path+"?wait=true", nil, &made); err != nil {
		return err
	}
	file := path + "/" + url.PathEscape(made.Result.Name)
	defer key.do(context.WithoutCancel(ctx), "DELETE", file, nil, nil)
	return key.download(ctx, file, w)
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
	slow := key
	slow.wait = qdrantSlow
	for i, coll := range slices.Sorted(maps.Keys(files)) {
		// Qdrant's own folder for snapshots, in the container, not in the
		// volume
		inside := "/qdrant/snapshots/kingo-pod-" + strconv.Itoa(i) + ".snapshot"
		if _, err := output(ctx, m.Podman, nil, "cp", files[coll], name+":"+inside); err != nil {
			return fmt.Errorf("the collection %s did not go into Qdrant: %w", coll, err)
		}
		err := slow.do(ctx, "PUT", "/collections/"+url.PathEscape(coll)+"/snapshots/recover?wait=true",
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
