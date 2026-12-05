package keys

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"filippo.io/age"
)

// pluginIdentity is age-plugin-se as an age.Identity: kingo-pod's own
// client of age's plugin protocol (identity-v1, age-plugin spec), for two
// things age's own client (filippo.io/age/plugin 1.3.2) does not do. It
// runs the plugin by its path: age's client finds it on PATH only, and
// changing PATH for a moment changes it for the whole kp, where the apps
// start Podman beside it. And it keeps the kind of an error: "identity"
// means the plugin could not load the key from this Secure Enclave, which
// age's client reports as text only.
type pluginIdentity struct {
	ctx      context.Context
	path     string
	identity string

	said         []string // what the plugin showed (msg): macOS's words
	notInEnclave string   // its error of the kind identity
}

var b64 = base64.RawStdEncoding.Strict()

// writeStanza writes one stanza of age's format: "-> type args…", then
// the body in base64, in lines of 64, the last one shorter (maybe empty).
func writeStanza(w io.Writer, typ string, args []string, body []byte) error {
	line := "-> " + strings.Join(append([]string{typ}, args...), " ") + "\n"
	enc := b64.EncodeToString(body)
	var b strings.Builder
	b.WriteString(line)
	for len(enc) >= 64 {
		b.WriteString(enc[:64] + "\n")
		enc = enc[64:]
	}
	b.WriteString(enc + "\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// readStanza reads one stanza.
func readStanza(r *bufio.Reader) (typ string, args []string, body []byte, err error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", nil, nil, err
	}
	head, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "-> ")
	if !ok {
		return "", nil, nil, fmt.Errorf("age-plugin-se wrote %q, not a stanza", line)
	}
	f := strings.Fields(head)
	if len(f) == 0 {
		return "", nil, nil, errors.New("age-plugin-se wrote a stanza without a type")
	}
	var enc strings.Builder
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return "", nil, nil, err
		}
		l = strings.TrimSuffix(l, "\n")
		enc.WriteString(l)
		if len(l) < 64 {
			break
		}
	}
	body, err = b64.DecodeString(enc.String())
	return f[0], f[1:], body, err
}

// Unwrap runs age-plugin-se with the identity and the file's stanzas, and
// answers what it asks: "ok" to a message (it shows macOS's error when
// Touch ID fails) and to the file key, "fail" to a question, which a key
// in the Secure Enclave never asks.
func (p *pluginIdentity) Unwrap(stanzas []*age.Stanza) (fileKey []byte, err error) {
	cmd := exec.CommandContext(p.ctx, p.path, "--age-plugin=identity-v1")
	cmd.Dir = os.TempDir()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		in.Close()
		if werr := cmd.Wait(); err != nil && werr != nil && stderr.Len() > 0 {
			err = fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr.String()))
		}
	}()
	w := bufio.NewWriter(in)
	if err := writeStanza(w, "add-identity", []string{p.identity}, nil); err != nil {
		return nil, err
	}
	for _, s := range stanzas {
		if err := writeStanza(w, "recipient-stanza", append([]string{"0", s.Type}, s.Args...), s.Body); err != nil {
			return nil, err
		}
	}
	if err := writeStanza(w, "done", nil, nil); err != nil {
		return nil, err
	}
	if err := w.Flush(); err != nil {
		return nil, err
	}
	r := bufio.NewReader(out)
	reply := func(typ string) error {
		if err := writeStanza(w, typ, nil, nil); err != nil {
			return err
		}
		return w.Flush()
	}
	for {
		typ, args, body, err := readStanza(r)
		if err != nil {
			return nil, fmt.Errorf("age-plugin-se: %w", err)
		}
		switch typ {
		case "msg":
			p.said = append(p.said, strings.TrimSpace(string(body)))
			err = reply("ok")
		case "file-key":
			fileKey = body
			err = reply("ok")
		case "error":
			if err := reply("ok"); err != nil {
				return nil, err
			}
			if len(args) > 0 && args[0] == "identity" {
				p.notInEnclave = strings.TrimSpace(string(body))
			}
			return nil, fmt.Errorf("age-plugin-se: %s", strings.TrimSpace(string(body)))
		case "done":
			if fileKey == nil {
				return nil, age.ErrIncorrectIdentity
			}
			return fileKey, nil
		case "request-secret", "request-public", "confirm":
			err = reply("fail")
		default:
			err = reply("unsupported")
		}
		if err != nil {
			return nil, err
		}
	}
}
