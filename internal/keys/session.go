package keys

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// The variables that bring a session's key to `kp keys get`. kp puts them
// into nono's environment only: nono runs `kp keys get` outside the
// sandbox with its own environment (proxy_runtime.rs of nono 0.83:
// run_capture_command clears nothing), and the agent gets only the
// variables the profile allows (allow_vars), never these.
const (
	SessionVar = "KINGO_KEY_SESSION" // the socket
	TokenVar   = "KINGO_KEY_TOKEN"   // what proves the asker came from nono
)

// Session holds one opened key while an agent runs: Touch ID asks once
// per start, however often nono asks for the key (its cache lasts 15
// minutes). It answers on a Unix socket in a folder of its own (0700),
// and only to a request with its token. The agent cannot reach the
// socket: the sandbox refuses Unix sockets (under Linux the lock of
// sandbox-exec, on a Mac nono's network rules), and the token never
// reaches it.
type Session struct {
	ln     net.Listener
	dir    string
	token  string
	id     string
	value  string
	done   chan struct{}
	served atomic.Int64
}

// Served is how often the session gave the key: once per ask of nono,
// which asks again when its cache ran out.
func (s *Session) Served() int { return int(s.served.Load()) }

// Serve starts the session for the key id with its value; the socket's
// folder is made under base (kp's state folder), or in the temporary
// folder where base is too deep for a socket's path.
func Serve(base, id, value string) (*Session, error) {
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "key-")
	if err == nil && len(filepath.Join(dir, "s")) > 100 { // sun_path: 104 bytes on a Mac
		os.Remove(dir)
		dir, err = os.MkdirTemp("", "kp-key-")
	}
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s := &Session{ln: ln, dir: dir, token: hex.EncodeToString(tok), id: id, value: value, done: make(chan struct{})}
	go s.serve()
	return s, nil
}

// Env is what nono's environment gets, for `kp keys get`.
func (s *Session) Env() []string {
	return []string{SessionVar + "=" + filepath.Join(s.dir, "s"), TokenVar + "=" + s.token}
}

// Close ends the session and removes its folder.
func (s *Session) Close() {
	s.ln.Close()
	<-s.done
	os.RemoveAll(s.dir)
}

func (s *Session) serve() {
	defer close(s.done)
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.answer(c)
	}
}

// answer reads "<token> <id>" and gives the key, or "no".
func (s *Session) answer(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, 512)).ReadString('\n')
	if err != nil {
		return
	}
	tok, id, _ := strings.Cut(strings.TrimSpace(line), " ")
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 || id != s.id {
		io.WriteString(c, "no\n")
		return
	}
	if _, err := io.WriteString(c, "ok "+s.value+"\n"); err == nil {
		s.served.Add(1)
	}
}

// ErrNoSession: kp keys get runs outside a session (getenv names none).
var ErrNoSession = errors.New("no session")

// Fetch asks the session that getenv names for the key id.
func Fetch(getenv func(string) string, id string) (string, error) {
	path, tok := getenv(SessionVar), getenv(TokenVar)
	if path == "" || tok == "" {
		return "", ErrNoSession
	}
	c, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		return "", fmt.Errorf("the session of kp, which holds your key, did not answer: %w", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, tok+" "+id+"\n"); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(io.LimitReader(c, 8192)).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("the session of kp, which holds your key, did not answer: %w", err)
	}
	value, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "ok ")
	if !ok {
		return "", fmt.Errorf("the session of kp holds no key %q for this request", id)
	}
	return value, nil
}
