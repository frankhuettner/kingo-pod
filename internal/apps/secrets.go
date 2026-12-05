package apps

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Secrets are the passwords and keys of a course's apps, made on this
// laptop, so that no two laptops share one (Skizze, "Keys"; kingo 1.x had
// one class password for all). They live in ~/.config/kingo/apps/, where
// the sandbox grants nothing. Only what kingo can make anew: n8n and
// Langflow keep the keys that lock their data in their own volumes, so a
// lost file costs no data (Frank, 1 Dec: "ok zu allem").
type Secrets struct {
	Postgres struct {
		Kingo    string `toml:"kingo"` // the superuser, for kingo alone
		N8n      string `toml:"n8n"`
		Langflow string `toml:"langflow"`
		Student  string `toml:"student"` // n8n's workflows write classroom with it
		Agent    string `toml:"agent"`   // reads classroom, builds in schema project
		Metabase string `toml:"metabase"`
	} `toml:"postgres"`
	N8n struct {
		Email    string `toml:"email"`     // the login in n8n's page
		Password string `toml:"password"`  //
		KingoKey string `toml:"kingo-key"` // kingo's API key, with every scope
		AgentKey string `toml:"agent-key"` // the agent's, with fewer (part 4c)
	} `toml:"n8n"`
	Langflow struct {
		APIKey string `toml:"api-key"`
		N8nKey string `toml:"n8n-key"` // n8n's, for its credential Langflow (run flows) (part 7a)
	} `toml:"langflow"`
	Metabase struct {
		Email    string `toml:"email"`     // the login in Metabase's page, once the account is there
		Password string `toml:"password"`  //
		KingoKey string `toml:"kingo-key"` // kingo's API key, in the group Administrators
	} `toml:"metabase"`
	// App are the apps' own secrets (App.Secrets): "n8n-runners" →
	// "auth-token" → the token.
	App map[string]map[string]string `toml:"app,omitempty"`
	// Sums of what kingo put into the apps last: "n8n OpenRouter (your key)" → the
	// sum of the credential. kingo puts it again only when it changed.
	Sums map[string]string `toml:"sums,omitempty"`
}

const secretsNote = "# The passwords and keys of this course's apps. kingo-pod made them on this\n" +
	"# laptop; only you can read this file. Do not share it.\n\n"

// LoadSecrets reads the file at path; a missing file gives empty secrets.
func LoadSecrets(path string) (Secrets, error) {
	var s Secrets
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, toml.Unmarshal(data, &s)
}

// EnsureSecrets reads the file at path and makes what is missing. It writes
// the file only then, readable by the student alone.
func EnsureSecrets(path string) (Secrets, error) {
	s, err := LoadSecrets(path)
	if err != nil {
		return s, err
	}
	changed := false
	fill := func(v *string, make func() string) {
		if *v == "" {
			*v, changed = make(), true
		}
	}
	for _, v := range []*string{&s.Postgres.Kingo, &s.Postgres.N8n, &s.Postgres.Langflow, &s.Postgres.Student, &s.Postgres.Agent, &s.Postgres.Metabase} {
		fill(v, password)
	}
	for _, a := range table {
		for _, x := range a.Secrets {
			if s.Get(a.Name, x.Name) != "" {
				continue
			}
			if s.App == nil {
				s.App = map[string]map[string]string{}
			}
			if s.App[a.Name] == nil {
				s.App[a.Name] = map[string]string{}
			}
			make := password
			if x.Login {
				make = n8nPassword
			}
			s.App[a.Name][x.Name], changed = make(), true
		}
	}
	if !changed {
		return s, nil
	}
	return s, SaveSecrets(path, s)
}

// Named are the passwords and keys in s, by what they are, as the student
// reads it: "the agent's key for n8n".
func (s Secrets) Named() map[string]string {
	out := map[string]string{
		"kingo-pod's key for n8n": s.N8n.KingoKey, "the agent's key for n8n": s.N8n.AgentKey, "your password for n8n": s.N8n.Password,
		"the key for Langflow": s.Langflow.APIKey, "n8n's key for Langflow": s.Langflow.N8nKey, "a password of PostgreSQL": s.Postgres.Student,
		"the agent's password for PostgreSQL": s.Postgres.Agent, "kingo-pod's password for PostgreSQL": s.Postgres.Kingo,
		"n8n's password for PostgreSQL": s.Postgres.N8n, "Langflow's password for PostgreSQL": s.Postgres.Langflow,
		"Metabase's password for PostgreSQL": s.Postgres.Metabase, "kingo-pod's key for Metabase": s.Metabase.KingoKey,
		"your password for Metabase": s.Metabase.Password,
	}
	for _, a := range table {
		for _, x := range a.Secrets {
			out[x.Named] = s.Get(a.Name, x.Name)
		}
	}
	return out
}

// Get is the app app's own secret called name; "" when there is none yet.
func (s Secrets) Get(app, name string) string { return s.App[app][name] }

// slot names one thing kingo keeps in the app app: "n8n OpenRouter (your key)".
func slot(app, name string) string { return app + " " + name }

// forget forgets what kingo put into the app app: it puts it all in again.
func (s *Secrets) forget(app string) {
	for k := range s.Sums {
		if strings.HasPrefix(k, slot(app, "")) {
			delete(s.Sums, k)
		}
	}
}

// put makes or changes one thing kingo keeps in an app, slot ("n8n
// openrouter"): made when it is not there, changed when kingo's sum of it
// changed since, else left as it is, so that a change the student made in
// the app stays. It notes the sum and saves.
func (s *Secrets) put(slot, sum string, there bool, make, change, save func() error) error {
	var err error
	switch {
	case !there:
		err = make()
	case s.Sums[slot] != sum:
		err = change()
	default:
		return nil
	}
	if err != nil {
		return err
	}
	return s.note(slot, sum, save)
}

// note notes v in slot and saves.
func (s *Secrets) note(slot, v string, save func() error) error {
	if s.Sums == nil {
		s.Sums = map[string]string{}
	}
	s.Sums[slot] = v
	return save()
}

// SaveSecrets writes s to path, readable by the student alone.
func SaveSecrets(path string, s Secrets) error {
	data, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append([]byte(secretsNote), data...), 0o600, 0o700)
}

// password is 32 hex characters: 128 bits, and nothing a shell or SQL would
// read as more than letters.
func password() string { return hex.EncodeToString(random(16)) }

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand)
	return b
}
