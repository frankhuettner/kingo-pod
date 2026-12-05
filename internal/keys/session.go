package keys

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"filippo.io/age"
)

// The variables that bring a session's key to `kp keys get`. kp puts them
// into nono's environment only: nono runs `kp keys get` outside the
// sandbox with its own environment (nono 0.83, proxy_runtime.rs:
// run_capture_command clears nothing), and the agent gets only the
// variables the profile allows (allow_vars), never these.
const (
	SessionVar = "KINGO_KEY_SESSION" // the socket
	TokenVar   = "KINGO_KEY_TOKEN"   // what the asker must know
)

// Session holds the opened file key while an agent runs: Touch ID asks
// once per start, however often nono asks for the key (its cache lasts
// 15 minutes). On each ask it opens the key as keys.toml holds it then,
// so a key replaced meanwhile goes to the agent. It answers on a Unix
// socket in a folder of its own (0700), only to a request with its token,
// and only to a process that Peer accepts: kp itself, started by nono
// (NonoChild). The agent cannot reach the socket at all: the sandbox
// refuses Unix sockets (under Linux the lock of sandbox-exec, on a Mac
// nono's network rules).
type Session struct {
	File string              // keys.toml
	ID   string              // the key nono may ask for
	Key  *age.X25519Identity // the file key, opened
	// Peer says whether the process pid may ask; nil: everyone (tests).
	Peer func(pid int) error
	// Log notes an asker it refused, for kp's log; nil: none.
	Log func(msg string, args ...any)

	ln     net.Listener
	dir    string
	token  string
	wg     sync.WaitGroup
	served atomic.Int64
}

// Serve starts s: its socket's folder goes under base, kp's state
// folder, which the sandbox cannot write (never the temporary folder:
// under Linux nono opens /tmp to the agent). Folders that sessions before
// left behind (kp killed) go first: their sockets answer no one.
func (s *Session) Serve(base string) error {
	s.token = rand.Text()
	if err := os.MkdirAll(base, 0o700); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(base, "key-*"))
	for _, d := range old {
		if fi, err := os.Stat(d); err != nil || time.Since(fi.ModTime()) < staleAfter {
			continue // another kp may be making its socket right now
		}
		if c, err := net.DialTimeout("unix", filepath.Join(d, "s"), time.Second); err == nil {
			c.Close() // a session of another start that runs
			continue
		}
		os.RemoveAll(d) // no socket, or one that no one answers: kp was killed
	}
	dir, err := os.MkdirTemp(base, "key-") // 0700
	if err != nil {
		return err
	}
	if len(filepath.Join(dir, "s")) > 100 { // sun_path: 104 bytes on a Mac
		os.Remove(dir)
		return fmt.Errorf("the path of %s is too long for a socket", base)
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	s.ln, s.dir = ln, dir
	s.wg.Add(1)
	go s.serve()
	return nil
}

// Env is what nono's environment gets, for `kp keys get`.
func (s *Session) Env() []string {
	return []string{SessionVar + "=" + filepath.Join(s.dir, "s"), TokenVar + "=" + s.token}
}

// Served is how often the session gave the key: once per ask of nono,
// which asks again when its cache ran out.
func (s *Session) Served() int { return int(s.served.Load()) }

// Close ends the session and removes its folder.
func (s *Session) Close() {
	s.ln.Close()
	s.wg.Wait()
	os.RemoveAll(s.dir)
}

func (s *Session) serve() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() { // one at a time would let an idle asker hold up nono's
			defer s.wg.Done()
			s.answer(c)
		}()
	}
}

// answer reads "<token> <id>" and gives the key, or "no". The asker is
// checked once it asked: another kp that only looks whether the session
// lives (Serve) asks nothing, and is not a refusal to note.
func (s *Session) answer(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, 512)).ReadString('\n')
	if err != nil {
		return
	}
	if s.Peer != nil {
		pid, err := peerPID(c)
		if err == nil {
			err = s.Peer(pid)
		}
		if err != nil {
			if s.Log != nil {
				s.Log("key session refused", "pid", pid, "why", err.Error())
			}
			io.WriteString(c, "no\n")
			return
		}
	}
	tok, id, _ := strings.Cut(strings.TrimSpace(line), " ")
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 || id != s.ID {
		io.WriteString(c, "no\n")
		return
	}
	value, err := s.current()
	if err != nil {
		io.WriteString(c, "no "+strings.ReplaceAll(err.Error(), "\n", " ")+"\n")
		return
	}
	if _, err := io.WriteString(c, "ok "+value+"\n"); err == nil {
		s.served.Add(1)
	}
}

// current is the key as keys.toml holds it now.
func (s *Session) current() (string, error) {
	f, err := Load(s.File)
	if err != nil {
		return "", err
	}
	k, ok := f.Find(s.ID)
	switch {
	case !ok:
		return "", fmt.Errorf("there is no key named %q any more", s.ID)
	case !k.IsSealed():
		return k.Value, nil
	}
	return OpenWith(s.Key, k)
}

// staleAfter: a folder of a session younger than this is left alone, even
// without a socket: another kp may be between MkdirTemp and Listen.
const staleAfter = 10 * time.Second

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
		why := strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(line, "\n"), "no"))
		if why == "" {
			why = "it refused the request"
		}
		return "", fmt.Errorf("the session of kp gave no key %q: %s", id, why)
	}
	return value, nil
}

// NonoChild accepts a process that runs kp (self) as `kp keys get <id>`,
// and whose parent runs nono and is a child of this kp: the command nono
// starts for the key. The agent is nono's child too, but runs Claude Code
// or OpenCode, or under Linux first `kp sandbox-exec`, which the argument
// check refuses; what the agent starts is one step further from this kp,
// so a kp it starts is refused. Under Linux nono makes itself
// undumpable, and its program (/proc/<pid>/exe) cannot be read (CI
// 47545264358): there its name (comm) must be nono. Only kp starts
// children of kp, so no process of the sandbox can be one.
func NonoChild(nono, self, id string) func(pid int) error {
	return func(pid int) error {
		if exe := exePath(pid); !sameFile(exe, self) {
			return fmt.Errorf("it runs %q, not kp", exe)
		}
		if args, err := argvOf(pid); err != nil || !IsKeysGet(args, id) {
			return fmt.Errorf("it runs kp with %q, not keys get %s: %v", args, id, err)
		}
		parent, err := parentPID(pid)
		if err != nil {
			return err
		}
		if up, err := parentPID(parent); err != nil || up != os.Getpid() {
			return fmt.Errorf("its parent %d (%s) is not a child of this kp (%d), but of %d (%s): %v", parent, nameOf(parent), os.Getpid(), up, nameOf(up), err)
		}
		if exe := exePath(parent); exe != "" {
			if !sameFile(exe, nono) {
				return fmt.Errorf("its parent runs %q, not nono", exe)
			}
		} else if name := commOf(parent); name != "nono" {
			return fmt.Errorf("its parent %d is %q, not nono", parent, name)
		}
		return nil
	}
}

// IsKeysGet reports whether args, a process's arguments, are kp keys get
// id: the command nono runs for the key (agent.Build's KeyCommand).
func IsKeysGet(args []string, id string) bool {
	return len(args) == 4 && args[1] == "keys" && args[2] == "get" && args[3] == id
}

// nameOf names a process for kp's log: its program, or its name.
func nameOf(pid int) string {
	if exe := exePath(pid); exe != "" {
		return exe
	}
	return commOf(pid)
}

// exePath is the program pid runs, or "".
func exePath(pid int) string {
	p, err := exeOf(pid)
	if err != nil {
		return ""
	}
	return p
}

func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
