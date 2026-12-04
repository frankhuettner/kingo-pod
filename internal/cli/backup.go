package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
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
	spare           string // a backup that stays: kingo undo is about to read it
}

// backingUp is a backup under way.
type backingUp struct {
	done   chan struct{}
	cancel context.CancelFunc
	about  backup.About
	kept   bool
	err    error
	dbErr  error // a database could not be saved; known once done is closed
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
	var dumps, files sync.WaitGroup
	dbErr := func() error { return nil }
	if t.dir != "" { // beside the apps' part: the agent waits for the longer, not for both
		files.Go(func() {
			snap, err := project.Snap(t.dir, t.outOfGit...)
			if err == nil {
				err = mk.PartSummed(backup.Files, snap.Sum, func(w io.Writer) error { return snap.Pack(t.dir, w) })
			}
			if err != nil {
				mk.Miss("your files are not in the backup: " + err.Error())
			}
		})
	}
	if t.apps != nil {
		dbErr = a.backUpApps(ctx, mk, *t.apps, t.m.Alone(), t.executions, &dumps)
	}
	files.Wait()
	go func() {
		defer close(b.done)
		defer cancel()
		dumps.Wait()
		b.dbErr = dbErr() // also a dump that failed after it began (code review of step 4)
		if err := ctx.Err(); err != nil {
			mk.Abort()
			b.err = err
			return
		}
		b.about, b.kept, b.err = mk.Finish(a.Now(), t.spare)
	}()
	return b, nil
}

// backUpApps starts the dumps of the course's databases (each in dumps)
// and returns once each has begun; then it takes the workflows and flows.
// dbErr says which databases it could not save, once dumps are done.
func (a *App) backUpApps(ctx context.Context, mk *backup.Making, c apps.Course, m *apps.Manager, executions bool, dumps *sync.WaitGroup) (dbErr func() error) {
	running, err := m.Running(ctx, c)
	if err != nil {
		mk.Miss("the data of the apps is not in the backup, because Podman did not answer")
		return func() error { return err }
	}
	if !running["postgres"] {
		mk.Miss("the data of the apps is not in the backup, because the apps are not running")
		return func() error { return nil } // nothing changed since they stopped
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
				mk.Miss("the database " + db + " is not in the backup: " + err.Error())
				mu.Lock()
				failed = errors.Join(failed, fmt.Errorf("kingo-pod could not save the database %s: %w", db, err))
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
	var items sync.WaitGroup
	for _, name := range apps.ItemApps {
		if !slices.Contains(c.On, name) {
			continue
		}
		app, _ := apps.Lookup(name)
		what := fmt.Sprintf("the %ss of %s", app.Item, app.Label) // "the workflows of n8n"
		if !running[name] {
			mk.Miss(fmt.Sprintf("%s are not in the backup as files, because %s is not running", what, app.Label))
			continue
		}
		items.Go(func() {
			list, err := m.Items(ctx, c, name)
			for id, raw := range list {
				// an item as the newest backup has it is linked, not written
				if err = mk.PartSummed(backup.Item(name, id), backup.SumOf(raw), func(w io.Writer) error { _, err := w.Write(raw); return err }); err != nil {
					break
				}
			}
			if err != nil {
				mk.Miss(what + " are not in the backup as files: " + err.Error())
			}
		})
	}
	// what an app without a database of its own keeps: Qdrant's
	// collections, each as a snapshot made only when it changed (part 6d)
	for _, app := range c.Snapshots() {
		what := fmt.Sprintf("the %s of %s", app.Holds, app.Label) // "the collections of Qdrant"
		if !running[app.Name] {
			mk.Miss(fmt.Sprintf("%s are not in the backup, because %s is not running", what, app.Label))
			continue
		}
		items.Go(func() {
			var names []string
			err := m.BackUp(ctx, c, app.Name, func(name, sum string, write func(io.Writer) error) error {
				names = append(names, url.PathEscape(name)+"\n")
				return mk.PartSummed(backup.Snapshot(app.Name, name), sum, write)
			})
			if err == nil {
				list := []byte(strings.Join(names, ""))
				err = mk.PartSummed(backup.Snapshots(app.Name), backup.SumOf(list), func(w io.Writer) error { _, err := w.Write(list); return err })
			}
			if err != nil {
				mk.Miss(what + " are not in the backup: " + err.Error())
			}
		})
	}
	items.Wait()
	return func() error {
		mu.Lock()
		defer mu.Unlock()
		return failed
	}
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
		fmt.Fprintf(a.Err, "! kingo-pod could not make the backup %s: %v\n", what, b.err)
	case b.kept && len(b.about.Missing) > 0:
		fmt.Fprintf(a.Err, "! The backup %s is not complete.\n", what)
		for _, m := range b.about.Missing {
			fmt.Fprintf(a.Err, "  %s.\n", upper(m))
		}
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
	slow := time.AfterFunc(2*time.Second, func() { fmt.Fprintln(a.Err, "  kingo-pod is saving your work before the session …") })
	b, err := a.startBackup(ctx, t)
	slow.Stop()
	if err != nil {
		fmt.Fprintf(a.Err, "! kingo-pod could not save your work before this session: %v\n", err)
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
	m.Say("kingo-pod is saving the data of the apps before it starts their new versions …")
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

// backupCmd makes a backup now: hidden, for tests and as a way out; the
// students' way is kingo undo, then + Save this moment (Frank, 2 Dec:
// "verborgen bleiben").
func (a *App) backupCmd() *cobra.Command {
	var executions bool
	cmd := &cobra.Command{
		Use:    "backup [<folder>] [--executions]",
		Short:  "save the project's files and its apps' data now",
		Hidden: true,
		Args:   cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return a.backupNow(c.Context(), firstArg(args), executions)
		},
	}
	cmd.Flags().BoolVar(&executions, "executions", false, "save n8n's executions too; only the 3 newest such backups keep them")
	return cmd
}

func (a *App) backupNow(ctx context.Context, want string, executions bool) error {
	p, err := a.backupProject(want)
	if err != nil {
		return err
	}
	about, err := a.save(ctx, a.undoingFor(p).backUp(backup.Saved, executions))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "✓ kingo-pod saved the backup in %s\n", a.short(about.Dir))
	for _, m := range about.Missing {
		fmt.Fprintf(a.Err, "! %s.\n", upper(m))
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
	return strings.TrimSuffix(a.day(b.When)+", "+whyWords[b.Why], ", ")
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
