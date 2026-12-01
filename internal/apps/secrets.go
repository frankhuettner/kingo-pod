package apps

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
)

// Secrets are the passwords and keys of a course's apps, made on this
// laptop, so that no two laptops share one (Skizze, "Keys"; kingo 1.x had
// one class password for all). They live in ~/.config/kingo/apps/, where
// the sandbox grants nothing.
type Secrets struct {
	Postgres struct {
		Kingo    string `toml:"kingo"` // the superuser, for kingo alone
		N8n      string `toml:"n8n"`
		Langflow string `toml:"langflow"`
		Student  string `toml:"student"` // n8n's workflows write classroom with it
		Agent    string `toml:"agent"`   // reads classroom, builds in schema project
	} `toml:"postgres"`
	N8n struct {
		EncryptionKey string `toml:"encryption-key"`
	} `toml:"n8n"`
	Langflow struct {
		SecretKey string `toml:"secret-key"`
	} `toml:"langflow"`
}

const secretsNote = "# The passwords and keys of this course's apps. kingo made them on this\n" +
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
	for _, v := range []*string{&s.Postgres.Kingo, &s.Postgres.N8n, &s.Postgres.Langflow, &s.Postgres.Student, &s.Postgres.Agent, &s.N8n.EncryptionKey} {
		fill(v, password)
	}
	fill(&s.Langflow.SecretKey, fernetKey)
	if !changed {
		return s, nil
	}
	data, err := toml.Marshal(s)
	if err != nil {
		return s, err
	}
	return s, fsx.WriteFile(path, append([]byte(secretsNote), data...), 0o600, 0o700)
}

// password is 32 hex characters: 128 bits, and nothing a shell or SQL would
// read as more than letters.
func password() string { return hex.EncodeToString(random(16)) }

// fernetKey is what Langflow takes as its secret key: 32 bytes in url-safe
// base64 (probe 3 of step 4: "Fernet key must be 32 url-safe base64-encoded
// bytes").
func fernetKey() string { return base64.URLEncoding.EncodeToString(random(32)) }

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand)
	return b
}
