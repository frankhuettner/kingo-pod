package apps

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/fsx"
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
	// Settle is how long Up gives an app without an address to stop right
	// after its start, if it would (n8n's runners, Mail): it has no port on
	// the laptop to ask whether it is ready (plan of step 6). 0: Up only
	// looks once.
	Settle time.Duration
	// PostgresWait is how long Up waits for PostgreSQL; 0: 2 minutes.
	PostgresWait time.Duration
	// MemTotal is the laptop's memory in bytes, 0 when unknown: on a Mac
	// the machine gets no more than macOS can spare.
	MemTotal func() uint64
	// BeforeNewVersions saves the apps' data before Up starts them in new
	// versions, which change their databases (Skizze: "Langflow und n8n
	// migrieren ihre Datenbank"); the apps run in their old versions then,
	// as the course was (its ports may have been others). nil: Up saves
	// nothing.
	BeforeNewVersions func(ctx context.Context, was Course) error
	// Lock is the file of the lock of all apps (see Hold); "": none.
	Lock string
}

// sayMu lets one line through Say at a time: the apps start, answer and
// get their images side by side.
var sayMu sync.Mutex

// say says a line through Say.
func (m *Manager) say(format string, args ...any) {
	sayMu.Lock()
	defer sayMu.Unlock()
	m.Say(format, args...)
}

// FilesForApps is the folder in the project that the apps read and write,
// as /files-for-apps (Skizze, "Projekt-Ordner").
const FilesForApps = "files-for-apps"

// OtherCourseError: the apps of another course run. Only one course's apps
// run at a time (Skizze, "Apps und Ports").
type OtherCourseError struct{ Courses []string }

func (e *OtherCourseError) Error() string {
	return fmt.Sprintf("the apps of %s are running now. Only the apps of one course can run at a time", strings.Join(e.Courses, " and "))
}

// PortError: a port the course needs is taken by another program.
type PortError struct {
	App  string
	Port int
}

func (e *PortError) Error() string {
	return fmt.Sprintf("port %d, which %s needs, is taken by another program on this laptop. Stop that program, then start the apps again", e.Port, e.App)
}

// others are the other courses whose apps run now.
func others(list []container, c Course) []string {
	var out []string
	for _, k := range list {
		if k.State == "running" && k.Course != c.Name && !slices.Contains(out, k.Course) {
			out = append(out, k.Course)
		}
	}
	slices.Sort(out)
	return out
}

// StopAll stops the apps of every course.
func (m *Manager) StopAll(ctx context.Context) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	if down, err := m.machineState(ctx); err != nil || down != "" {
		return err // without the machine nothing runs
	}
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
	err = stopEach(ctx, m.Podman, []string{"stop"}, names)
	m.sayEnded(ctx, names)
	return err
}

// sayEnded names each of the containers names that did not stop within
// its time, so that Podman ended it (exit code 137): a mail Mail was
// sending stays at sending, and n8n counts a run that was under way as
// crashed. kp down says so, for support (Frank, 5 Dec 2026: "Ja, Zeile
// zeigen").
func (m *Manager) sayEnded(ctx context.Context, names []string) {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return // the stop said what went wrong
	}
	for _, k := range list {
		if k.ExitCode == 137 && slices.Contains(names, k.Name) {
			// StopAll stops every course's apps: which course's n8n it was
			a, ok := appOf(k.Name)
			what := a.Label + " of " + k.Course
			if !ok { // an app this kp does not know
				what = k.Name
			}
			m.say("! %s did not stop within %d s. Podman ended it.", what, a.stopSeconds())
		}
	}
}

// stopEach runs "podman <verb> -t <seconds>" for the containers names,
// each with its app's time to stop (App.Stop), and PostgreSQL after every
// app that uses it: Mail notes what it sent, n8n and Langflow end their
// work while it still runs. Stopped beside it, n8n and Langflow did not
// end within their time and Podman killed them: every kp down took 10 s
// (CI run 47519749333, exit code 137; part 6q). The apps' groups, one per
// time, stop at the same time; PostgreSQL gets its turn also when one of
// them failed.
func stopEach(ctx context.Context, r Runner, verb, names []string) error {
	by := map[int][]string{}
	var pg []string
	pgSeconds := 0
	for _, name := range names {
		a, _ := appOf(name)
		if s := a.stopSeconds(); a.Name == "postgres" {
			pg, pgSeconds = append(pg, name), s
		} else {
			by[s] = append(by[s], name)
		}
	}
	stop := func(seconds int, names []string) error {
		_, err := output(ctx, r, nil, slices.Concat(verb, []string{"-t", strconv.Itoa(seconds)}, names)...)
		return err
	}
	errs := make([]error, len(by), len(by)+1)
	var wg sync.WaitGroup
	for i, s := range slices.Sorted(maps.Keys(by)) {
		wg.Go(func() { errs[i] = stop(s, by[s]) })
	}
	wg.Wait()
	if len(pg) > 0 {
		errs = append(errs, stop(pgSeconds, pg))
	}
	return errors.Join(errs...)
}

// appOf is the app of the container name: "kingo-pod-<course>-<app>".
func appOf(name string) (App, bool) {
	for _, a := range table {
		if strings.HasSuffix(name, "-"+a.Name) {
			return a, true
		}
	}
	return App{}, false
}

// stopSeconds is how long Podman gives the app to stop (App.Stop).
func (a App) stopSeconds() int { return cmp.Or(a.Stop, 10) }

// wait is a's stopSeconds for podman's -t.
func (a App) wait() string { return strconv.Itoa(a.stopSeconds()) }

// Up starts the course's apps, making what is missing: secrets, network,
// volumes, containers, PostgreSQL's roles and databases. A container made
// another way than now (a new image, a new port) is made anew; its data
// stays in its volume. Up returns when every app answers, or after Wait.
func (m *Manager) Up(ctx context.Context, c Course) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	if err := m.Ready(ctx, c); err != nil {
		return err
	}
	have, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	if others := others(have, c); len(others) > 0 {
		return &OtherCourseError{Courses: others}
	}
	// every port first, so that a taken one shows before a long download
	stopped := false
	for _, a := range c.Apps() {
		if k := find(have, c.Container(a.Name)); k == nil || k.State != "running" {
			stopped = true
			if a.Port == 0 {
				continue
			}
			if err := m.freePort(ctx, a, c.HostPort(a)); err != nil {
				return err
			}
		}
	}
	// the images of all apps at once, before any starts (start gets one
	// that a running app lacks after an update)
	if stopped {
		if err := m.Pull(ctx, c); err != nil {
			return err
		}
	}
	// before any container starts, also the old ones (code review of step 4)
	if err := m.filesForApps(c); err != nil {
		return err
	}
	if m.changing(c, have) && m.BeforeNewVersions != nil {
		was := wasCourse(c, have)
		if err := m.startAsWere(ctx, was); err != nil {
			return fmt.Errorf("the apps did not start in their old versions, so kingo-pod could not save their data before the new versions: %w", err)
		}
		if err := m.BeforeNewVersions(ctx, was); err != nil {
			return fmt.Errorf("kingo-pod did not start the new versions of the apps, because it could not save their data first: %w", err)
		}
		if have, err = containers(ctx, m.Podman); err != nil { // they run now
			return err
		}
	}
	sec, err := EnsureSecrets(m.Secrets)
	if err != nil {
		return err
	}
	// rootless Podman, as every student's on Linux: kingo runs as no root
	keepID := m.GOOS == "linux" && os.Geteuid() != 0
	ips, err := m.network(ctx, c)
	if err != nil {
		return err
	}
	// began: the apps that started or restarted now, PostgreSQL first, as
	// in the table; forPG: the apps stopped for a new PostgreSQL
	began, forPG := map[string]bool{}, map[string]bool{}
	// what to wait for: not an app without an address that ran on as it
	// was, beside an app that ran on too; containers saw it run, and it
	// has nothing to answer
	var wait []App
	for _, a := range c.Apps() {
		img, err := c.Image(a.Name)
		if err != nil {
			return err
		}
		args, env := m.runArgs(c, a, sec, keepID, ips)
		if err := m.writeFiles(c, a, sec); err != nil {
			return err
		}
		now := find(have, c.Container(a.Name))
		if now != nil && forPG[a.Name] { // stopped a moment ago for the new PostgreSQL
			k := *now
			k.State, k.HeldPort = "exited", true
			now = &k
		}
		var before func()
		if a.Name == "postgres" {
			before = func() {
				for _, name := range m.stopUsers(ctx, c, have) {
					forPG[name] = true
				}
			}
		}
		began[a.Name], err = m.start(ctx, c, a, img, args, env, now, before)
		if err != nil {
			return fmt.Errorf("%s did not start: %w", a.Label, err)
		}
		switch {
		case a.Name == "postgres":
			if err := m.preparePostgres(ctx, c, sec); err != nil {
				return err
			}
		case began["postgres"] && !began[a.Name] && a.DB:
			// it ran on with its connection to the PostgreSQL that went (a
			// PostgreSQL started again, or one stopUsers could not stop):
			// n8n then said "Database is not ready!" for minutes, while its
			// readiness said 200 (CI run 47006015644)
			if _, err := output(ctx, m.Podman, nil, "restart", "-t", a.wait(), c.Container(a.Name)); err != nil {
				return fmt.Errorf("%s did not restart: %w", a.Label, err)
			}
			began[a.Name] = true
		}
		if began[a.Name] || began[a.With] || a.Health != "" || a.Port != 0 {
			wait = append(wait, a)
		}
	}
	if err := m.waitFor(ctx, c, wait, true); err != nil {
		return err
	}
	return m.setUp(ctx, c, sec)
}

// setUp makes what the apps need to work for the student: n8n's account,
// the API keys, the credentials and Langflow's variables. What it makes
// it notes in the secrets file at once, so that a failure halfway costs
// nothing the next time. One token of Langflow's serves the whole setUp
// (langflowToken).
func (m *Manager) setUp(ctx context.Context, c Course, sec Secrets) error {
	ctx = context.WithValue(ctx, langflowTokenKey{}, new(string))
	for _, a := range c.Apps() {
		if err := m.setUpApp(ctx, c, a, &sec); err != nil {
			return err
		}
	}
	return nil
}

// setUpApp is setUp for the app a.
func (m *Manager) setUpApp(ctx context.Context, c Course, a App, sec *Secrets) error {
	save := func() error { return SaveSecrets(m.Secrets, *sec) }
	var err error
	if h := appHooks[a.Name]; h.setUp != nil {
		err = h.setUp(ctx, m, c, sec, save)
	}
	if err == nil {
		err = m.putTemplates(ctx, c, a.Name, sec, save)
	}
	if err != nil {
		return fmt.Errorf("kingo-pod could not set up %s: %w", a.Label, err)
	}
	return nil
}

// filesForApps makes files-for-apps/ in the project a real folder, and
// each folder of the project an app works in (App.Folder: notebooks/).
// The agent can write in the project: a link there would hand the apps
// whatever it points to, such as the student's home folder, since Podman
// follows it when it mounts the folder, at each start of the apps: so
// before each.
func (m *Manager) filesForApps(c Course) error {
	root, err := os.OpenRoot(c.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	folders := []string{FilesForApps}
	for _, a := range c.Apps() {
		if name, _, ok := strings.Cut(a.Folder, ":"); ok && !slices.Contains(folders, name) {
			folders = append(folders, name)
		}
	}
	for _, f := range folders {
		links, err := fsx.RealDir(root, f, 0o755)
		for _, l := range links {
			m.say("! %s", fsx.LinkNote(l))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// find is the container called name in list, or nil.
func find(list []container, name string) *container {
	if i := slices.IndexFunc(list, func(k container) bool { return k.Name == name }); i >= 0 {
		return &list[i]
	}
	return nil
}

// stopUsers stops the course's running apps that hold a connection to
// PostgreSQL (their own database, or Mail's role), right before PostgreSQL
// is made anew under them, as after an update: it cut their work off
// without a word, as kp down did before part 6q (a review of rc.16). They
// stop each in its time, and Up's loop starts them again. Apps without
// one (Jupyter's kernels, Qdrant) run on. A stop that fails is only said:
// PostgreSQL goes all the same, as before. It returns the apps it stopped.
func (m *Manager) stopUsers(ctx context.Context, c Course, have []container) []string {
	var names, stopped []string
	for _, a := range c.Apps() {
		if !a.DB && a.Name != "mail" {
			continue
		}
		if k := find(have, c.Container(a.Name)); k != nil && k.State == "running" {
			names, stopped = append(names, k.Name), append(stopped, a.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if err := stopEach(ctx, m.Podman, []string{"stop"}, names); err != nil {
		m.say("! kingo-pod could not stop every app before it made PostgreSQL anew: %v", err)
	}
	return stopped
}

// start makes the container of a, or starts now, the one there is. began
// is false only for one that ran on as it was. before, if not nil, runs
// right before a container that runs is made anew, once its image is here.
func (m *Manager) start(ctx context.Context, c Course, a App, img Image, args, env []string, now *container, before func()) (began bool, err error) {
	name := c.Container(a.Name)
	sum := configSum(slices.Concat(args, []string{img.Ref()}, env))
	if now != nil && now.Config == sum {
		if now.State == "running" {
			return false, nil
		}
		_, err := output(ctx, m.Podman, nil, "start", name)
		return true, err
	}
	// the image first: the old container stays while the download fails
	if ok, err := exists(ctx, m.Podman, "image", img.Ref()); err != nil {
		return true, err
	} else if !ok {
		m.say("kingo-pod is downloading %s %s …", a.Label, img.Tag)
		if _, err := output(ctx, m.Podman, nil, "pull", "-q", img.Ref()); err != nil {
			return true, err
		}
	}
	if now != nil { // made another way: anew, with the same volume
		if before != nil && now.State == "running" {
			before()
		}
		if _, err := output(ctx, m.Podman, nil, "rm", "-f", "-t", a.wait(), name); err != nil {
			return true, err
		}
		if (now.State == "running" || now.HeldPort) && a.Port > 0 { // it held the port until now
			if err := m.freePort(ctx, a, c.HostPort(a)); err != nil {
				return true, err
			}
		}
	}
	// --ignore: one that is there stays as it is
	if a.Data != "" {
		if _, err := output(ctx, m.Podman, nil, "volume", "create", "--ignore", "--label", labelCourse+"="+c.Name, c.Volume(a.Name)); err != nil {
			return true, err
		}
	}
	// the passwords in a file, not on the command line, where ps shows them
	if err := os.MkdirAll(m.Temp, 0o700); err != nil {
		return true, err
	}
	f, err := os.CreateTemp(m.Temp, "env-")
	if err != nil {
		return true, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.Join(env, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return true, err
	}
	run := slices.Concat(args, []string{"--env-file", f.Name(), "--label", labelConfig + "=" + sum, img.Ref()})
	if _, err = output(ctx, m.Podman, nil, run...); err == nil {
		return true, nil
	}
	if healed, herr := m.healGhost(ctx, name); herr != nil {
		return true, herr
	} else if healed {
		_, err = output(ctx, m.Podman, nil, run...)
	}
	return true, err
}

// network makes the course's network, if it is missing, and gives each
// app its address there: the network's tenth address and on, in the order
// of the table (PostgreSQL .10, n8n .11, Langflow .12). The apps find one
// another by these, written into /etc/hosts (runArgs), not by Podman's
// DNS: after PostgreSQL was made anew, n8n and Langflow could not find
// its name for a while (aardvark-dns of Podman 4.9.3; CI runs 46565020212,
// 46581155625).
func (m *Manager) network(ctx context.Context, c Course) (map[string]string, error) {
	if _, err := output(ctx, m.Podman, nil, "network", "create", "--ignore", "--label", labelCourse+"="+c.Name, c.Network()); err != nil {
		return nil, err
	}
	out, err := output(ctx, m.Podman, nil, "network", "inspect", c.Network(), "--format", "{{range .Subnets}}{{.Subnet}} {{end}}")
	if err != nil {
		return nil, err
	}
	for _, f := range strings.Fields(string(out)) {
		p, err := netip.ParsePrefix(f)
		if err != nil || !p.Addr().Is4() {
			continue
		}
		ips := map[string]string{}
		ip, last := p.Masked().Addr(), netip.Addr{}
		for range 10 {
			ip = ip.Next()
		}
		for _, a := range table {
			ips[a.Name], last = ip.String(), ip
			ip = ip.Next()
		}
		// the last app's, and one after it: the broadcast address is no host's
		if !p.Contains(last) || !p.Contains(ip) {
			continue
		}
		return ips, nil
	}
	return nil, fmt.Errorf("the network %s has no IPv4 subnet that kingo-pod can use. Podman shows these subnets: %q", c.Network(), strings.TrimSpace(string(out)))
}

// runArgs is the podman run command line of a's container, without the
// image, its environment and the label with its sum. env is the
// environment, one KEY=value each. ips are the apps' addresses in the
// course's network (network): a's own, and in its /etc/hosts the others'
// by both their names (networkNames), and a's by its app's name, which is
// the same in a course and in its preview, so that a course's templates
// reach postgres and http://langflow:7860 in both (part 7a). Ports only on
// 127.0.0.1; no restart policy, because without systemd nothing would
// restart it: kc starts the apps.
func (m *Manager) runArgs(c Course, a App, sec Secrets, keepID bool, ips map[string]string) (args, env []string) {
	args = []string{"run", "-d", "--name", c.Container(a.Name),
		"--label", labelCourse + "=" + c.Name, "--label", labelApp + "=" + a.Name,
		"--network", c.Network(), "--ip", ips[a.Name],
		// its time to stop also for a podman stop or restart kingo does not
		// make itself, e.g. typed by hand (part 7g); the machine's own
		// shutdown does not ask for it
		"--stop-timeout", a.wait(),
	}
	if a.Port > 0 {
		args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:%d", c.HostPort(a), a.Port))
	}
	if a.Data != "" {
		args = append(args, "-v", c.Volume(a.Name)+":"+a.Data)
	}
	// not the sidecars: a container stays as it is when one comes along
	for _, other := range c.Apps() {
		switch {
		case other.With != "":
		case other.Name == a.Name: // its container's name Podman writes itself
			args = append(args, "--add-host", NetworkHost(a.Name)+":"+ips[a.Name])
		default:
			for _, name := range c.networkNames(other.Name) {
				args = append(args, "--add-host", name+":"+ips[other.Name])
			}
		}
	}
	if name, inside, ok := strings.Cut(a.Folder, ":"); ok {
		args = append(args, "-v", filepath.Join(c.Dir, name)+":"+inside)
	}
	if h := appHooks[a.Name].files; h != nil {
		for _, inside := range slices.Sorted(maps.Keys(h(runCtx{m: m, c: c, a: a, sec: sec}))) {
			args = append(args, "-v", m.appFile(c, a, inside)+":"+inside+":ro")
		}
	}
	if name, inside, ok := strings.Cut(a.CourseFolder, ":"); ok && c.Source != "" {
		if fi, err := os.Stat(filepath.Join(c.Source, name)); err == nil && fi.IsDir() {
			args = append(args, "-v", filepath.Join(c.Source, name)+":"+inside+":ro")
		}
	}
	if uid, gid, ok := strings.Cut(a.KeepID, ":"); ok && keepID {
		args = append(args, "--userns", "keep-id:uid="+uid+",gid="+gid)
	}
	vars := map[string]string{"TZ": m.TZ}
	if h := appHooks[a.Name]; h.env != nil {
		maps.Copy(vars, h.env(runCtx{m: m, c: c, a: a, sec: sec}))
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if vars[k] != "" {
			env = append(env, k+"="+vars[k])
		}
	}
	return args, env
}

// anew makes the app called name anew: its container and its volume go,
// then, after the app's then, Up makes and sets them up (with the backup
// before new versions, BeforeNewVersions). Nothing goes while another
// course's apps run, as Up would not start this course's.
func (m *Manager) anew(ctx context.Context, c Course, name string, then func() error) error {
	have, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	if others := others(have, c); len(others) > 0 {
		return &OtherCourseError{Courses: others}
	}
	a, _ := Lookup(name)
	if _, err := output(ctx, m.Podman, nil, "rm", "-f", "-t", a.wait(), c.Container(name)); err != nil {
		return err
	}
	if _, err := output(ctx, m.Podman, nil, "volume", "rm", "-f", c.Volume(name)); err != nil {
		return err
	}
	if err := then(); err != nil {
		return err
	}
	return m.Up(ctx, c)
}

// appFile is where kingo-pod keeps the file inside of the app a: in a
// folder of the course's own beside the secrets file, which the agent's
// sandbox does not reach.
func (m *Manager) appFile(c Course, a App, inside string) string {
	return filepath.Join(filepath.Dir(m.Secrets), c.Name+"-"+a.Name, filepath.Base(inside))
}

// writeFiles writes the files of hooks.files for a: readable by all, for
// the user the app runs as in its container (CloudBeaver: 8978), which
// sees the file alone through its mount; in a folder only the student
// opens.
func (m *Manager) writeFiles(c Course, a App, sec Secrets) error {
	h := appHooks[a.Name].files
	if h == nil {
		return nil
	}
	for inside, text := range h(runCtx{m: m, c: c, a: a, sec: sec}) {
		if err := fsx.WriteFile(m.appFile(c, a, inside), []byte(text), 0o644, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// configSum is the sum of how a container was made: a container with
// another sum was made by another kingo or for other ports.
func configSum(args []string) string {
	h := sha256.Sum256([]byte(strings.Join(args, "\x00")))
	return hex.EncodeToString(h[:8])
}

// preparePostgres waits for PostgreSQL and makes its roles and databases.
// It runs at every start: it sets the passwords from the secrets file, and
// a course made before a role existed gets it. classroom, when it is new,
// gets the course's data.
func (m *Manager) preparePostgres(ctx context.Context, c Course, sec Secrets) error {
	if err := m.pgReady(ctx, c); err != nil {
		return err
	}
	files, err := DataFiles(c.Data)
	if err != nil {
		return err
	}
	// only course data needs to know whether initSQL makes classroom now
	had := true
	if len(files) > 0 {
		if had, err = m.hasDatabase(ctx, c, "classroom"); err != nil {
			return fmt.Errorf("kingo-pod could not check the database classroom: %w", err)
		}
		cut := false
		if had {
			if cut, err = m.cutOff(ctx, c, "classroom"); err != nil {
				return fmt.Errorf("kingo-pod could not check the database classroom: %w", err)
			}
		}
		if cut { // half the course data, and nothing of the student's yet
			if err := m.dropDatabase(ctx, c, "classroom"); err != nil {
				return fmt.Errorf("kingo-pod could not delete the half-loaded database classroom: %w", err)
			}
			had = false
		}
	}
	if err := m.roles(ctx, c, sec); err != nil {
		return err
	}
	if had {
		return nil
	}
	// the apps start all the same: one wrong file of the course must not
	// keep them down at each start (code review of 4g)
	if err := m.loadCourseData(ctx, c, "classroom"); err != nil {
		m.say("! The course data did not load: %v. kingo-pod tries again at the next start. If it fails again, tell your teacher.", err)
		return nil
	}
	return m.roles(ctx, c, sec) // the rights in the schemas the course data made
}

// roles makes PostgreSQL's roles and databases and sets the passwords.
func (m *Manager) roles(ctx context.Context, c Course, sec Secrets) error {
	// through stdin: a password on the command line shows in ps
	if _, err := m.psql(ctx, c, "postgres", strings.NewReader(initSQL(sec))); err != nil {
		return fmt.Errorf("kingo-pod could not set up the roles and databases in PostgreSQL: %w", err)
	}
	return nil
}

// pgReady waits until PostgreSQL takes connections.
func (m *Manager) pgReady(ctx context.Context, c Course) error {
	ready := func() bool {
		_, err := output(ctx, m.Podman, nil, "exec", c.Container("postgres"), "pg_isready", "-q", "-U", "kingo", "-h", "127.0.0.1")
		return err == nil
	}
	wait := cmp.Or(m.PostgresWait, 2*time.Minute)
	if !poll(ctx, wait, ready) {
		return fmt.Errorf("PostgreSQL was not ready after %s. See why with: kp logs postgres", wait)
	}
	return nil
}

// changing reports whether an app's container is there and would be made
// anew from another image: the course brings new versions of its apps.
func (m *Manager) changing(c Course, have []container) bool {
	for _, a := range c.Apps() {
		k := find(have, c.Container(a.Name))
		img, err := c.Image(a.Name)
		if k != nil && err == nil && k.Image != "" && k.Image != img.Ref() {
			return true
		}
	}
	return false
}

// wasCourse is c as its containers in have were made: on the ports they
// publish, which a new version may have changed (code review of step 4).
func wasCourse(c Course, have []container) Course {
	pg, _ := Lookup("postgres")
	if k := find(have, c.Container(pg.Name)); k != nil && k.Port != 0 {
		c.Offset = k.Port - pg.Port
	}
	return c
}

// startAsWere starts the course's containers as they are, in their old
// versions, and waits until they answer, so that a backup can read them.
func (m *Manager) startAsWere(ctx context.Context, c Course) error {
	have, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	var apps []App
	for _, a := range c.Apps() {
		k := find(have, c.Container(a.Name))
		if k == nil {
			continue // new in this version
		}
		apps = append(apps, a)
		if k.State != "running" {
			if _, err := output(ctx, m.Podman, nil, "start", k.Name); err != nil {
				return err
			}
		}
	}
	if find(have, c.Container("postgres")) != nil {
		if err := m.pgReady(ctx, c); err != nil {
			return err
		}
	}
	return m.waitFor(ctx, c, apps, false)
}

// initSQL makes the roles and databases (plan of step 4, probe 4):
//   - n8n, langflow and metabase own their databases; nobody else
//     connects there.
//   - student: n8n's workflows read and write the course's data in
//     classroom with it, and what the agent built; with the sequences, so
//     that a new row gets its serial id.
//   - agent: the coding agent reads classroom and builds only in its schema
//     project (Skizze, "Agenten": "eigene Rolle").
//   - the schemas the course data makes (mail.inbox) as public (code review
//     of step 4): student reads and writes, agent reads.
//
// The passwords are hex, so they go into the SQL as they are.
func initSQL(sec Secrets) string {
	p := sec.Postgres
	return fmt.Sprintf(`DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'n8n') THEN CREATE ROLE n8n LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'langflow') THEN CREATE ROLE langflow LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'student') THEN CREATE ROLE student LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'agent') THEN CREATE ROLE agent LOGIN; END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'metabase') THEN CREATE ROLE metabase LOGIN; END IF;
END $$;
ALTER ROLE kingo PASSWORD '%s';
ALTER ROLE n8n PASSWORD '%s';
ALTER ROLE langflow PASSWORD '%s';
ALTER ROLE student PASSWORD '%s';
ALTER ROLE agent PASSWORD '%s';
ALTER ROLE metabase PASSWORD '%s';
SELECT 'CREATE DATABASE n8n OWNER n8n' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'n8n')\gexec
SELECT 'CREATE DATABASE langflow OWNER langflow' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'langflow')\gexec
SELECT 'CREATE DATABASE metabase OWNER metabase' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'metabase')\gexec
SELECT 'CREATE DATABASE classroom' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'classroom')\gexec
REVOKE CONNECT ON DATABASE n8n, langflow, metabase, postgres FROM PUBLIC;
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
GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO student;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO student;
ALTER DEFAULT PRIVILEGES FOR ROLE agent IN SCHEMA project GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO student;
DO $$ DECLARE s name; BEGIN
  FOR s IN SELECT nspname FROM pg_namespace WHERE nspowner = 'kingo'::regrole AND nspname NOT IN ('public', 'project', 'information_schema') AND nspname NOT LIKE 'pg\_%%' LOOP
    EXECUTE format('GRANT USAGE ON SCHEMA %%I TO student, agent', s);
    EXECUTE format('GRANT SELECT ON ALL TABLES IN SCHEMA %%I TO agent', s);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA %%I TO student', s);
    EXECUTE format('GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA %%I TO student', s);
  END LOOP;
END $$;
`, p.Kingo, p.N8n, p.Langflow, p.Student, p.Agent, p.Metabase)
}

// stoppedEvery is how often waitFor asks whether an app's container still
// runs: one that stopped never answers.
var stoppedEvery = 5 * time.Second

// waitFor waits until each of apps answers; say: and says so. An app whose
// container stopped it waits for no longer.
func (m *Manager) waitFor(ctx context.Context, c Course, apps []App, say bool) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var late []string
	var stopped []App
	for _, a := range apps {
		if a.Health == "" {
			if a.Port == 0 {
				wg.Go(func() {
					select {
					case <-ctx.Done():
						return
					case <-time.After(m.Settle):
					}
					if m.running(ctx, c.Container(a.Name)) {
						if say {
							m.say("✓ %s is running", a.Label)
						}
						return
					}
					mu.Lock()
					defer mu.Unlock()
					stopped = append(stopped, a)
				})
			}
			continue
		}
		wg.Go(func() {
			gone, asked := false, time.Now()
			if poll(ctx, m.Wait, func() bool {
				if m.answers(ctx, c, a) {
					return true
				}
				if time.Since(asked) >= stoppedEvery {
					asked = time.Now()
					gone = !m.running(ctx, c.Container(a.Name))
				}
				return gone
			}) && !gone {
				if say {
					m.say("✓ %s is running at http://localhost:%d", a.Label, c.HostPort(a))
				}
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if gone {
				stopped = append(stopped, a)
			} else {
				late = append(late, a.Label)
			}
		})
	}
	wg.Wait()
	if len(stopped) > 0 {
		slices.SortFunc(stopped, func(x, y App) int { return strings.Compare(x.Name, y.Name) })
		labels := make([]string, len(stopped))
		for i, a := range stopped {
			labels[i] = a.Label
		}
		return fmt.Errorf("%s stopped right after the start. See why with: kp logs %s", strings.Join(labels, " and "), stopped[0].Name)
	}
	if len(late) > 0 {
		slices.Sort(late)
		return fmt.Errorf("%s did not answer within %s. The apps may still be starting. See what they do with: kp logs", strings.Join(late, " and "), m.Wait)
	}
	return nil
}

// running reports whether the container name runs; when Podman cannot
// say, it reports yes, so that waitFor goes on waiting.
func (m *Manager) running(ctx context.Context, name string) bool {
	out, err := output(ctx, m.Podman, nil, "container", "inspect", "--format", "{{.State.Running}}", name)
	return err != nil || strings.TrimSpace(string(out)) != "false"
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

// pollEvery is how often poll asks.
var pollEvery = 500 * time.Millisecond

// poll calls ok every pollEvery until it says yes, or until limit.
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
		case <-time.After(pollEvery):
		}
	}
}

// Logs shows the last lines of the logs of the course's apps; follow keeps
// showing them.
func (m *Manager) Logs(ctx context.Context, c Course, out io.Writer, follow bool, apps ...string) error {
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

// AppState is how an app of the course is now.
type AppState struct {
	App
	Port  int
	State string // "runs", "starting" (runs, does not answer yet), "stopped", "not made yet"
}

// States are the course's apps and how they are; it asks the apps that
// run at the same time. On a Mac whose machine does not run, none runs.
func (m *Manager) States(ctx context.Context, c Course) ([]AppState, error) {
	down, err := m.machineState(ctx)
	if err != nil {
		return nil, err
	}
	var list []container
	if down == "" {
		if list, err = containers(ctx, m.Podman); err != nil {
			return nil, err
		}
	}
	out := make([]AppState, len(c.Apps()))
	var wg sync.WaitGroup
	for i, a := range c.Apps() {
		out[i] = AppState{App: a, Port: c.HostPort(a), State: "not made yet"}
		switch k := find(list, c.Container(a.Name)); {
		case down == "stopped": // made or not, it does not run
			out[i].State = "stopped"
		case k == nil:
		case k.State != "running":
			out[i].State = "stopped"
		case a.Health == "":
			out[i].State = "runs"
		default:
			wg.Go(func() {
				out[i].State = "starting"
				if m.answers(ctx, c, a) {
					out[i].State = "runs"
				}
			})
		}
	}
	wg.Wait()
	return out, nil
}

// Restart restarts the app called name and waits until it answers.
func (m *Manager) Restart(ctx context.Context, c Course, name string) error {
	release, err := m.Hold()
	if err != nil {
		return err
	}
	defer release()
	a, _ := Lookup(name)
	if err := m.filesForApps(c); err != nil {
		return err
	}
	if _, err := output(ctx, m.Podman, nil, "restart", "-t", a.wait(), c.Container(name)); err != nil {
		return err
	}
	if name != "postgres" {
		return m.waitFor(ctx, c, []App{a}, true)
	}
	if err := m.pgReady(ctx, c); err != nil {
		return err
	}
	// the apps that run on it hold a connection to the one that went: they
	// start again too (CI run 47006015644)
	have, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	var on []App
	for _, b := range c.Apps() {
		if k := find(have, c.Container(b.Name)); b.DB && k != nil && k.State == "running" {
			if _, err := output(ctx, m.Podman, nil, "restart", "-t", b.wait(), k.Name); err != nil {
				return err
			}
			on = append(on, b)
		}
	}
	return m.waitFor(ctx, c, on, true)
}

// postgresRuns says, as an error, that the course's PostgreSQL does not
// run: a new password goes straight into an app's database (n8n's,
// Metabase's).
func (m *Manager) postgresRuns(ctx context.Context, c Course) error {
	list, err := containers(ctx, m.Podman)
	if err != nil {
		return err
	}
	if k := find(list, c.Container("postgres")); k == nil || k.State != "running" {
		return errors.New("the apps are not running. Start them first with: kp up")
	}
	return nil
}

// newPassword runs sql in the database of the app called app, as kingo:
// it gives the app's account a new password and prints the account's
// email, which newPassword returns (n8n, Metabase). Through stdin, so
// that ps shows nothing.
func (m *Manager) newPassword(ctx context.Context, c Course, app, sql string) (string, error) {
	a, _ := Lookup(app)
	out, err := m.psql(ctx, c, app, strings.NewReader(sql), "-At")
	if err != nil {
		return "", fmt.Errorf("kingo-pod could not give %s a new password: %w", a.Label, err)
	}
	email, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if email == "" {
		return "", fmt.Errorf("kingo-pod could not give %s a new password, because %s has no account", a.Label, a.Label)
	}
	return email, nil
}
