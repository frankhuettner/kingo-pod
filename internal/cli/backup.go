package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/frankhuettner/kingo-pod/v2/internal/apps"
	"github.com/frankhuettner/kingo-pod/v2/internal/backup"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// Backups of a course's project (plan of step 4, part 4f): before kc and
// ko, before the apps start in new versions, and on the student's word.
// kingo undo (part 4g) brings them back.

// toBackUp is what a backup takes.
type toBackUp struct {
	course, version string // the course, and its version in the project
	dir             string // the project; "": no files
	outOfGit        []string
	apps            *apps.Course // nil: no apps, or no Podman
	m               *apps.Manager
	why             string
	executions      bool
}

// backingUp is a backup under way.
type backingUp struct {
	done   chan struct{}
	cancel context.CancelFunc
	about  backup.About
	kept   bool
	err    error
	dbErr  error // a database could not be saved
}

// backupWait is how long a backup may take, from start to end.
var backupWait = 30 * time.Minute

// startBackup begins a backup. It returns once it holds what the agent
// could change: the files, the workflows and flows, and the snapshot of
// each database; the rest of the dumps goes on behind (Skizze, "Weg der
// Studierenden": "beginnt die Sicherung und öffnet dann gleich den
// Agenten"; "Der Agent öffnet, sobald pg_dump begonnen hat").
func (a *App) startBackup(ctx context.Context, t toBackUp) (*backingUp, error) {
	about := backup.About{When: a.Now().UTC(), Why: t.why, Kingo: version.Version, Course: t.course, Version: t.version}
	if t.apps != nil {
		about.Apps = t.apps.From
	}
	mk, err := backup.Begin(a.Places.Backups(t.course), about)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, backupWait)
	b := &backingUp{done: make(chan struct{}), cancel: cancel}
	var dumps sync.WaitGroup
	if t.apps != nil {
		b.dbErr = a.backUpApps(ctx, mk, *t.apps, alone(t.m), t.executions, &dumps)
	}
	if t.dir != "" {
		snap, err := project.Snap(t.dir, t.outOfGit...)
		if err == nil {
			err = mk.PartSummed(backup.Files, snap.Sum, func(w io.Writer) error { return snap.Pack(t.dir, w) })
		}
		if err != nil {
			mk.Miss("your files: " + err.Error())
		}
	}
	go func() {
		defer close(b.done)
		defer cancel()
		dumps.Wait()
		if err := ctx.Err(); err != nil {
			mk.Abort()
			b.err = err
			return
		}
		b.about, b.kept, b.err = mk.Finish(a.Now())
	}()
	return b, nil
}

// alone is m with a Podman that Ctrl-C in the terminal does not reach.
func alone(m *apps.Manager) *apps.Manager {
	p, ok := m.Podman.(apps.Podman)
	if !ok {
		return m
	}
	c := *m
	p.Alone = true
	c.Podman = p
	return &c
}

// backUpApps starts the dumps of the course's databases (each in dumps)
// and returns once each has begun; then it takes the workflows and flows.
// Its error says which databases it could not save.
func (a *App) backUpApps(ctx context.Context, mk *backup.Making, c apps.Course, m *apps.Manager, executions bool, dumps *sync.WaitGroup) error {
	running, err := m.Running(ctx, c)
	if err != nil {
		mk.Miss("the apps' data: Podman did not answer")
		return err
	}
	if !running["postgres"] {
		mk.Miss("the apps' data: they do not run")
		return nil // nothing changed since they stopped
	}
	var begun sync.WaitGroup
	var mu sync.Mutex
	var failed error
	dump := func(part, db string, sum backup.Summer, args []string) {
		var once sync.Once
		begun.Add(1)
		began := func() { once.Do(begun.Done) }
		dumps.Go(func() {
			defer began() // also when it failed before it began
			err := mk.Part(part, sum, func(w io.Writer) error { return m.Dump(ctx, c, db, args, w, began) })
			if err != nil {
				mk.Miss("the database " + db + ": " + err.Error())
				mu.Lock()
				failed = errors.Join(failed, fmt.Errorf("the database %s: %w", db, err))
				mu.Unlock()
			}
		})
	}
	for _, db := range c.Databases() {
		var args []string
		for _, t := range db.Logs {
			args = append(args, "--exclude-table-data="+t)
		}
		dump(backup.Database(db.Name), db.Name, backup.SQL(slices.Concat(db.Logs, db.Noise)...), args)
	}
	if executions && slices.Contains(c.On, "n8n") {
		dump(backup.Executions, "n8n", backup.Plain(), []string{"--data-only", "--table=" + apps.ExecutionTables})
	}
	begun.Wait()
	for _, app := range []struct {
		name, what string
		get        func(context.Context, apps.Course) (map[string][]byte, error)
	}{
		{"n8n", "n8n's workflows", m.Workflows},
		{"langflow", "Langflow's flows", m.Flows},
	} {
		if !slices.Contains(c.On, app.name) {
			continue
		}
		if !running[app.name] {
			mk.Miss(app.what + " as files: it does not run")
			continue
		}
		list, err := app.get(ctx, c)
		for id, raw := range list {
			if err = mk.Part(app.name+"/"+id+".json", backup.Plain(), func(w io.Writer) error { _, err := w.Write(raw); return err }); err != nil {
				break
			}
		}
		if err != nil {
			mk.Miss(app.what + " as files: " + err.Error())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return failed
}

// wait waits for the backup to end, and says what went wrong; what names
// the backup: "before this session".
func (b *backingUp) wait(a *App, what string) {
	if b == nil {
		return
	}
	<-b.done
	switch {
	case b.err != nil:
		fmt.Fprintf(a.Err, "! The backup %s did not work: %v\n", what, b.err)
	case b.kept && len(b.about.Missing) > 0:
		fmt.Fprintf(a.Err, "! The backup %s lacks %s.\n", what, strings.Join(b.about.Missing, "; "))
	}
}

// sessionBackup starts the backup before a session in the project p of a
// course: with its apps, when kc started them (s). It says so when it
// takes a while.
func (a *App) sessionBackup(ctx context.Context, p *project.Project, outOfGit []string, s *startingApps) *backingUp {
	if p.Course == "" || a.DryRun() {
		return nil
	}
	t := toBackUp{course: p.Course, version: p.CourseVersion, dir: p.Dir, outOfGit: outOfGit, why: backup.Session}
	if s != nil {
		t.apps, t.m = &s.c, s.m
	}
	slow := time.AfterFunc(2*time.Second, func() { fmt.Fprintln(a.Err, "  Saving your work before the session …") })
	b, err := a.startBackup(ctx, t)
	slow.Stop()
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo could not save your work before this session: %v\n", err)
		return nil
	}
	return b
}

// backupBeforeNewVersions saves the data of the apps of c before they start
// in new versions (apps.Manager.BeforeNewVersions); with the files of the
// course's project, if it has one.
func (a *App) backupBeforeNewVersions(ctx context.Context, c apps.Course, m *apps.Manager) error {
	t := toBackUp{course: c.Name, apps: &c, m: m, why: backup.Update}
	if l, err := a.loadProjects(); err == nil {
		if p := l.ByCourse(c.Name); p != nil {
			pc, _ := a.projectCourse(p)
			t.version, t.dir, t.outOfGit = p.CourseVersion, p.Dir, pc.OutOfGit()
		}
	}
	m.Say("Saving the apps' data before their new versions …")
	b, err := a.startBackup(ctx, t)
	if err != nil {
		return err
	}
	<-b.done
	if b.dbErr != nil {
		return b.dbErr
	}
	return b.err
}

// backupCmd makes a backup now: hidden; the students' way is kingo undo,
// then + Save this moment (part 4g).
func (a *App) backupCmd() *cobra.Command {
	var executions bool
	cmd := &cobra.Command{
		Use:    "backup [<folder>] [--executions]",
		Short:  "save the project's files and its apps' data now",
		Hidden: true,
		Args:   cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			want := ""
			if len(args) == 1 {
				want = args[0]
			}
			return a.backupNow(c.Context(), want, executions)
		},
	}
	cmd.Flags().BoolVar(&executions, "executions", false, "n8n's executions too; the newest 3 such backups keep them")
	return cmd
}

func (a *App) backupNow(ctx context.Context, want string, executions bool) error {
	l, err := a.loadProjects()
	if err != nil {
		return err
	}
	var p *project.Project
	if want != "" {
		if p = a.findProject(l, want); p == nil {
			return fmt.Errorf("%s is no kingo project. See yours: kingo projects", a.short(a.full(want)))
		}
	} else if p, _ = a.pick(l, a.cwd()); p == nil {
		return errors.New("backups belong to a course's project. Go to its folder, or name it")
	}
	if p.Course == "" {
		return fmt.Errorf("the project %s has no course, and only a course's projects have backups. Its files are in git", p.Name)
	}
	pc, _ := a.projectCourse(p)
	t := toBackUp{course: p.Course, version: p.CourseVersion, dir: p.Dir, outOfGit: pc.OutOfGit(), why: backup.Saved, executions: executions}
	if c, err := a.projectApps(p); err == nil {
		if m, err := a.courseManager(c); err == nil {
			t.apps, t.m = &c, m
		}
	}
	b, err := a.startBackup(ctx, t)
	if err != nil {
		return err
	}
	<-b.done
	if b.err != nil {
		return b.err
	}
	fmt.Fprintf(a.Out, "✓ Saved: %s\n", a.short(b.about.Dir))
	for _, m := range b.about.Missing {
		fmt.Fprintf(a.Err, "! Not in it: %s\n", m)
	}
	return nil
}

// lastBackup says when the newest backup of the course was made, and why;
// "" when there is none.
func (a *App) lastBackup(course string) string {
	list, err := backup.List(a.Places.Backups(course))
	if err != nil || len(list) == 0 {
		return ""
	}
	b := list[0]
	why := map[string]string{backup.Session: "before a session", backup.Update: "before new versions of the apps",
		backup.Undo: "before an undo", backup.Saved: "saved by you"}[b.Why]
	return strings.TrimSuffix(a.day(b.When)+", "+why, ", ")
}

// day says when t was, as a person would: "today 10:15", "yesterday
// 18:02", "2 Dec 09:30".
func (a *App) day(t time.Time) string {
	now := a.Now()
	t = t.In(now.Location())
	y1, m1, d1 := now.Date()
	y2, m2, d2 := t.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return "today " + t.Format("15:04")
	case now.AddDate(0, 0, -1).Format(time.DateOnly) == t.Format(time.DateOnly):
		return "yesterday " + t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}
