package apps

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Manager starts and stops the apps of a course.
type Manager struct {
	Podman  Runner
	GOOS    string
	Secrets string // the course's secrets file
	// Temp holds the apps' environment for a moment, while podman run
	// reads it: kingo's own folder, which the sandbox does not reach.
	Temp string
	TZ   string // the laptop's time zone, for the apps: "Asia/Seoul"
	Say  func(format string, args ...any)
	HTTP *http.Client
	// Wait is how long Up waits for the apps to answer.
	Wait time.Duration
	// PostgresWait is how long Up waits for PostgreSQL; 0: 2 minutes.
	PostgresWait time.Duration
}

// FilesForApps is the folder in the project that the apps read and write,
// as /files-for-apps (Skizze, "Projekt-Ordner").
const FilesForApps = "files-for-apps"

// OtherCourseError: the apps of another course run. Only one course's apps
// run at a time (Skizze, "Apps und Ports").
type OtherCourseError struct{ Courses []string }

func (e *OtherCourseError) Error() string {
	return fmt.Sprintf("the apps of %s run now; only one course's apps run at a time", strings.Join(e.Courses, " and "))
}

// PortError: a port the course needs is taken by another program.
type PortError struct {
	App  string
	Port int
}

func (e *PortError) Error() string {
	return fmt.Sprintf("port %d, which %s needs, is taken by another program on this laptop. Stop that program, then start again", e.Port, e.App)
}

// Others are the other courses whose apps run now.
func (m *Manager) Others(ctx context.Context, c Course) ([]string, error) {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, k := range list {
		if k.State == "running" && k.Course != c.Name && !slices.Contains(out, k.Course) {
			out = append(out, k.Course)
		}
	}
	slices.Sort(out)
	return out, nil
}

// StopAll stops the apps of every course.
func (m *Manager) StopAll(ctx context.Context) error {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	var names []string
	for _, k := range list {
		if k.State == "running" {
			names = append(names, k.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	_, err = output(ctx, m.Podman, nil, append([]string{"stop", "-t", "10"}, names...)...)
	return err
}

// Up starts the course's apps, making what is missing: secrets, network,
// volumes, containers, PostgreSQL's roles and databases. A container made
// another way than now (a new image, a new port) is made anew; its data
// stays in its volume. Up returns when every app answers, or after Wait.
func (m *Manager) Up(ctx context.Context, c Course) error {
	info, err := ReadInfo(ctx, m.Podman)
	if err != nil {
		return err
	}
	if others, err := m.Others(ctx, c); err != nil {
		return err
	} else if len(others) > 0 {
		return &OtherCourseError{Courses: others}
	}
	sec, err := EnsureSecrets(m.Secrets)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(c.Dir, FilesForApps), 0o755); err != nil {
		return err
	}
	if err := m.network(ctx, c); err != nil {
		return err
	}
	have, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	keepID := m.GOOS == "linux" && info.Rootless
	for _, a := range c.Apps() {
		args, env, err := m.runArgs(c, a, sec, keepID)
		if err != nil {
			return err
		}
		if err := m.start(ctx, c, a, args, env, have); err != nil {
			return fmt.Errorf("%s: %w", a.Label, err)
		}
		if a.Name == "postgres" {
			if err := m.preparePostgres(ctx, c, sec); err != nil {
				return err
			}
		}
	}
	return m.waitAll(ctx, c)
}

// start makes the container of a, or starts the one there is.
func (m *Manager) start(ctx context.Context, c Course, a App, args, env []string, have []container) error {
	name := c.Container(a.Name)
	sum := configSum(append(slices.Clone(args), env...))
	i := slices.IndexFunc(have, func(k container) bool { return k.Name == name })
	if i >= 0 && have[i].Config == sum {
		if have[i].State == "running" {
			return nil
		}
		if err := freePort(a, c.HostPort(a)); err != nil {
			return err
		}
		_, err := output(ctx, m.Podman, nil, "start", name)
		return err
	}
	if i >= 0 { // made another way: anew, with the same volume
		if _, err := output(ctx, m.Podman, nil, "rm", "-f", "-t", "10", name); err != nil {
			return err
		}
	}
	img, _ := c.Image(a.Name)
	if ok, err := exists(ctx, m.Podman, "image", img.Ref()); err != nil {
		return err
	} else if !ok {
		m.Say("Getting %s %s …", a.Label, img.Tag)
		if _, err := output(ctx, m.Podman, nil, "pull", "-q", img.Ref()); err != nil {
			return err
		}
	}
	if ok, err := exists(ctx, m.Podman, "volume", c.Volume(a.Name)); err != nil {
		return err
	} else if !ok {
		if _, err := output(ctx, m.Podman, nil, "volume", "create", "--label", labelCourse+"="+c.Name, c.Volume(a.Name)); err != nil {
			return err
		}
	}
	if err := freePort(a, c.HostPort(a)); err != nil {
		return err
	}
	// the passwords in a file, not on the command line, where ps shows them
	if err := os.MkdirAll(m.Temp, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(m.Temp, "env-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.Join(env, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	run := slices.Concat(args[:len(args)-1], []string{"--env-file", f.Name(), "--label", labelConfig + "=" + sum}, args[len(args)-1:])
	_, err = output(ctx, m.Podman, nil, run...)
	return err
}

// network makes the course's network, if it is missing.
func (m *Manager) network(ctx context.Context, c Course) error {
	ok, err := exists(ctx, m.Podman, "network", c.Network())
	if err != nil || ok {
		return err
	}
	_, err = output(ctx, m.Podman, nil, "network", "create", "--label", labelCourse+"="+c.Name, c.Network())
	return err
}

// freePort fails when another program holds port on 127.0.0.1.
func freePort(a App, port int) error {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return &PortError{App: a.Label, Port: port}
	}
	l.Close()
	return nil
}

// runArgs is the podman run command line of a's container, without its
// environment and the label with its sum; the image comes last. env is the
// environment, one KEY=value each. Ports only on 127.0.0.1; no restart
// policy, because without systemd nothing would restart it: kc starts the
// apps.
func (m *Manager) runArgs(c Course, a App, sec Secrets, keepID bool) (args, env []string, err error) {
	img, err := c.Image(a.Name)
	if err != nil {
		return nil, nil, err
	}
	args = []string{"run", "-d", "--name", c.Container(a.Name),
		"--label", labelCourse + "=" + c.Name, "--label", labelApp + "=" + a.Name,
		"--network", c.Network(),
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", c.HostPort(a), a.Port),
		"-v", c.Volume(a.Name) + ":" + a.Data,
	}
	if a.KeepID {
		args = append(args, "-v", filepath.Join(c.Dir, FilesForApps)+":/"+FilesForApps)
		if keepID {
			args = append(args, "--userns", "keep-id:uid=1000,gid=1000")
		}
	}
	vars := map[string]string{"TZ": m.TZ}
	pg := c.Container("postgres")
	switch a.Name {
	case "postgres":
		vars["POSTGRES_USER"] = "kingo"
		vars["POSTGRES_PASSWORD"] = sec.Postgres.Kingo
		vars["POSTGRES_DB"] = "postgres"
		// initdb trusts 127.0.0.1 without a password, unless told (CI run
		// 46554529623: a wrong password let agent in); preparePostgres
		// writes the rules again at each start
		vars["POSTGRES_INITDB_ARGS"] = "--auth-host=scram-sha-256"
	case "n8n":
		for k, v := range map[string]string{
			"DB_TYPE": "postgresdb", "DB_POSTGRESDB_HOST": pg, "DB_POSTGRESDB_PORT": "5432",
			"DB_POSTGRESDB_DATABASE": "n8n", "DB_POSTGRESDB_USER": "n8n", "DB_POSTGRESDB_PASSWORD": sec.Postgres.N8n,
			"N8N_ENCRYPTION_KEY":      sec.N8n.EncryptionKey,
			"N8N_SECURE_COOKIE":       "false", // http on this laptop
			"N8N_DIAGNOSTICS_ENABLED": "false", "N8N_VERSION_NOTIFICATIONS_ENABLED": "false",
			"N8N_PERSONALIZATION_ENABLED": "false",
			"N8N_RUNNERS_ENABLED":         "true", "N8N_RUNNERS_MAX_OLD_SPACE_SIZE": "512",
			"N8N_RESTRICT_FILE_ACCESS_TO": "/" + FilesForApps,
			// the address n8n shows for webhooks: the laptop's port, not 5678
			"WEBHOOK_URL":      fmt.Sprintf("http://localhost:%d/", c.HostPort(a)),
			"GENERIC_TIMEZONE": m.TZ,
		} {
			vars[k] = v
		}
	case "langflow":
		for k, v := range map[string]string{
			"LANGFLOW_DATABASE_URL": fmt.Sprintf("postgresql://langflow:%s@%s:5432/langflow", sec.Postgres.Langflow, pg),
			"LANGFLOW_AUTO_LOGIN":   "true", "LANGFLOW_SECRET_KEY": sec.Langflow.SecretKey,
			"LANGFLOW_CONFIG_DIR": "/app/data", "LANGFLOW_HOST": "0.0.0.0", "LANGFLOW_PORT": "7860",
			"DO_NOT_TRACK": "true",
			// flows may call the course's other apps, and files-for-apps/
			"LANGFLOW_SSRF_ALLOWED_HOSTS":         strings.Join([]string{pg, c.Container("n8n"), "localhost", "127.0.0.1", "host.containers.internal"}, ","),
			"LANGFLOW_RESTRICT_LOCAL_FILE_ACCESS": "false",
		} {
			vars[k] = v
		}
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if vars[k] != "" {
			env = append(env, k+"="+vars[k])
		}
	}
	return append(args, img.Ref()), env, nil
}

// configSum is the sum of how a container was made: a container with
// another sum was made by another kingo or for other ports.
func configSum(args []string) string {
	h := sha256.Sum256([]byte(strings.Join(args, "\x00")))
	return hex.EncodeToString(h[:8])
}

// preparePostgres waits for PostgreSQL and makes its roles and databases.
// It runs at every start: it sets the passwords from the secrets file, and
// a course made before a role existed gets it.
func (m *Manager) preparePostgres(ctx context.Context, c Course, sec Secrets) error {
	name := c.Container("postgres")
	ready := func() bool {
		_, err := output(ctx, m.Podman, nil, "exec", name, "pg_isready", "-q", "-U", "kingo", "-h", "127.0.0.1")
		return err == nil
	}
	wait := cmp.Or(m.PostgresWait, 2*time.Minute)
	if !poll(ctx, wait, ready) {
		return fmt.Errorf("PostgreSQL did not get ready in %s. See: kingo logs postgres", wait)
	}
	// who may come in, and how: written at each start, so that no image's
	// default and no older volume lets anyone in without a password
	if _, err := output(ctx, m.Podman, strings.NewReader(HBA),
		"exec", "-i", name, "sh", "-c", `cat > "$PGDATA/pg_hba.conf"`); err != nil {
		return fmt.Errorf("PostgreSQL: who may come in: %w", err)
	}
	// through stdin: a password on the command line shows in ps
	_, err := output(ctx, m.Podman, strings.NewReader("SELECT pg_reload_conf();\n"+InitSQL(sec)),
		"exec", "-i", name, "psql", "-U", "kingo", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-q")
	if err != nil {
		return fmt.Errorf("PostgreSQL: the roles and databases: %w", err)
	}
	return nil
}

// HBA is PostgreSQL's pg_hba.conf: over the network, also from 127.0.0.1
// (the port on the laptop), only with a password; without one only through
// the socket inside the container, which kingo uses with podman exec and
// the agent cannot reach.
const HBA = `# kingo writes this file at each start (plan of step 4).
local all all trust
host all all all scram-sha-256
`

// InitSQL makes the roles and databases (plan of step 4, probe 4):
//   - n8n and langflow own their databases; nobody else connects there.
//   - student: n8n's workflows read and write the course's data in
//     classroom with it.
//   - agent: the coding agent reads classroom and builds only in its schema
//     project (Skizze, "Agenten": "eigene Rolle").
//
// The passwords are hex, so they go into the SQL as they are.
func InitSQL(sec Secrets) string {
	p := sec.Postgres
	return fmt.Sprintf(`DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'n8n') THEN CREATE ROLE n8n LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'langflow') THEN CREATE ROLE langflow LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'student') THEN CREATE ROLE student LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'agent') THEN CREATE ROLE agent LOGIN; END IF;
END $$;
ALTER ROLE kingo PASSWORD '%s';
ALTER ROLE n8n PASSWORD '%s';
ALTER ROLE langflow PASSWORD '%s';
ALTER ROLE student PASSWORD '%s';
ALTER ROLE agent PASSWORD '%s';
SELECT 'CREATE DATABASE n8n OWNER n8n' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'n8n')\gexec
SELECT 'CREATE DATABASE langflow OWNER langflow' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'langflow')\gexec
SELECT 'CREATE DATABASE classroom' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'classroom')\gexec
REVOKE CONNECT ON DATABASE n8n, langflow, postgres FROM PUBLIC;
\c classroom
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA IF NOT EXISTS project AUTHORIZATION agent;
GRANT USAGE ON SCHEMA public, project TO student;
GRANT USAGE ON SCHEMA public TO agent;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO agent;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO student;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO agent;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO student;
ALTER DEFAULT PRIVILEGES FOR ROLE agent IN SCHEMA project GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO student;
`, p.Kingo, p.N8n, p.Langflow, p.Student, p.Agent)
}

// waitAll waits until every app of c answers, and says so.
func (m *Manager) waitAll(ctx context.Context, c Course) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var late []string
	for _, a := range c.Apps() {
		if a.Health == "" {
			continue
		}
		wg.Go(func() {
			if poll(ctx, m.Wait, func() bool { return m.answers(ctx, c, a) }) {
				m.Say("✓ %s: http://localhost:%d", a.Label, c.HostPort(a))
				return
			}
			mu.Lock()
			late = append(late, a.Label)
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(late) > 0 {
		slices.Sort(late)
		return fmt.Errorf("%s did not answer in %s. It may still be starting; see: kingo logs", strings.Join(late, " and "), m.Wait)
	}
	return nil
}

// answers reports whether a answers on its health address now.
func (m *Manager) answers(ctx context.Context, c Course, a App) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", c.HostPort(a), a.Health), nil)
	if err != nil {
		return false
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// poll calls ok every second until it says yes, or until limit.
func poll(ctx context.Context, limit time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(limit)
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

// Down stops the course's apps; their data stays.
func (m *Manager) Down(ctx context.Context, c Course) error {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	var names []string
	for _, k := range list {
		if k.Course == c.Name && k.State == "running" {
			names = append(names, k.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	_, err = output(ctx, m.Podman, nil, append([]string{"stop", "-t", "10"}, names...)...)
	return err
}

// AppState is how an app of the course is now.
type AppState struct {
	App
	Port    int
	State   string // "running", "stopped", "missing"
	Answers bool
}

// States are the course's apps and how they are.
func (m *Manager) States(ctx context.Context, c Course) ([]AppState, error) {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return nil, err
	}
	var out []AppState
	for _, a := range c.Apps() {
		s := AppState{App: a, Port: c.HostPort(a), State: "missing"}
		if i := slices.IndexFunc(list, func(k container) bool { return k.Name == c.Container(a.Name) }); i >= 0 {
			s.State = "stopped"
			if list[i].State == "running" {
				s.State = "running"
				s.Answers = a.Health == "" || m.answers(ctx, c, a)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// Logs shows the last lines of the apps' logs; follow keeps showing them.
func (m *Manager) Logs(ctx context.Context, c Course, out io.Writer, follow bool, apps ...string) error {
	if len(apps) == 0 {
		for _, a := range c.Apps() {
			apps = append(apps, a.Name)
		}
	}
	args := []string{"logs", "--tail", "100"}
	if len(apps) > 1 {
		args = append(args, "--names")
	}
	if follow {
		args = append(args, "-f")
	}
	for _, a := range apps {
		args = append(args, c.Container(a))
	}
	return m.Podman.Run(ctx, nil, out, out, args...)
}
