package apps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDump(t *testing.T) {
	c := testCourse(t)
	f := &fake{dumpHold: make(chan struct{})}
	m := &Manager{Podman: f}
	var buf bytes.Buffer
	begun := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- m.Dump(context.Background(), c, "n8n", []string{"--exclude-table-data=execution*"}, &buf, func() { close(begun) })
	}()
	// begun comes with the first bytes, while pg_dump still runs
	select {
	case <-begun:
	case <-time.After(5 * time.Second):
		t.Fatal("begun did not come")
	}
	select {
	case err := <-done:
		t.Fatalf("Dump ended before pg_dump: %v", err)
	default:
	}
	close(f.dumpHold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if buf.String() != dumpOf("n8n") {
		t.Errorf("dump: %q", buf.String())
	}
	want := []string{"exec", "kingo-pod-abp-fmba-2027-postgres", "pg_dump", "-U", "kingo", "-d", "n8n", "--exclude-table-data=execution*"}
	if !slices.Equal(f.calls[0], want) {
		t.Errorf("called %v", f.calls[0])
	}
	f.failOn = "pg_dump"
	if err := m.Dump(context.Background(), c, "n8n", nil, &buf, nil); !errors.As(err, new(*PodmanError)) {
		t.Errorf("a failed pg_dump: %v", err)
	}
}

func TestDatabases(t *testing.T) {
	c := testCourse(t)
	var names []string
	for _, db := range c.Databases() {
		names = append(names, db.Name)
		if db.Name == "n8n" && !slices.Contains(db.Logs, ExecutionTables) {
			t.Errorf("n8n's executions: %+v", db)
		}
	}
	if !slices.Equal(names, []string{"classroom", "n8n", "langflow"}) {
		t.Errorf("databases: %v", names)
	}
	c.On = nil
	if dbs := c.Databases(); len(dbs) != 1 || dbs[0].Name != "classroom" {
		t.Errorf("without apps: %+v", dbs)
	}
}

func TestWorkflowsAndFlows(t *testing.T) {
	c, f, n8n, lf := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	for i := range 120 { // three pages of 50
		n8n.AddWorkflow(fmt.Sprintf("wf%03d", i), fmt.Sprintf("Workflow %d", i))
	}
	wfs, err := m.Workflows(ctx, c)
	if err != nil || len(wfs) != 120 || !strings.Contains(string(wfs["wf119"]), `"name":"Workflow 119"`) {
		t.Fatalf("workflows: %d %v", len(wfs), err)
	}
	lf.AddFlow("f-1", "Triage", false)
	lf.AddFlow("f-2", "Reply", false)
	lf.AddFlow("ex-1", "Basic Prompting", true)
	flows, err := m.Flows(ctx, c)
	if got := slices.Sorted(maps.Keys(flows)); err != nil || !slices.Equal(got, []string{"f-1", "f-2"}) {
		t.Errorf("flows: %v %v", got, err)
	}
	// an ID that cannot name a file
	lf.AddFlow("../../x", "Bad", false)
	if _, err := m.Flows(ctx, c); err == nil {
		t.Error("a flow with the ID ../../x")
	}
}

// Up saves the apps' data before it starts them in new versions, which
// change their databases; not when only how kingo starts them changed.
func TestUpSavesBeforeNewVersions(t *testing.T) {
	c, f, _, _ := withApps(t)
	m := newManager(t, f)
	ctx := context.Background()
	saved := 0
	m.BeforeNewVersions = func(context.Context, Course) error { saved++; return nil }
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if saved != 0 {
		t.Fatal("saved before the first start")
	}
	newer := maps.Clone(sets["2.0.0"])
	img := newer["n8n"]
	img.Digest = "sha256:" + strings.Repeat("e", 64)
	newer["n8n"] = img
	sets["2.9.9"] = newer
	defer delete(sets, "2.9.9")
	c.From = "2.9.9"
	// and other ports: the old versions answer on theirs (code review of
	// step 4)
	old := c.Offset
	c.Offset = freeOffset(t)
	defer func(w time.Duration) { m.Wait = w }(m.Wait)
	m.Wait = 2 * time.Second

	m.BeforeNewVersions = func(_ context.Context, was Course) error {
		saved++
		if was.Offset != old || was.From != c.From {
			t.Errorf("the course as it was: offset %d, from %s", was.Offset, was.From)
		}
		if len(f.called("rm")) > 0 {
			t.Error("a container went before the backup")
		}
		return errors.New("the disk is full")
	}
	if err := m.Up(ctx, c); err == nil || !strings.Contains(err.Error(), "the disk is full") {
		t.Fatalf("Up after a failed backup: %v", err)
	}
	if saved != 1 || len(f.called("rm")) > 0 {
		t.Fatalf("saved %d, rm %v", saved, f.called("rm"))
	}
	c.Offset = old // the fake apps answer on the old ports only
	m.BeforeNewVersions = func(context.Context, Course) error { saved++; return nil }
	if err := m.Up(ctx, c); err != nil {
		t.Fatal(err)
	}
	if rm := f.called("rm"); saved != 2 || len(rm) != 1 || rm[0][len(rm[0])-1] != c.Container("n8n") {
		t.Errorf("saved %d, rm %v", saved, rm)
	}
	// the new versions run: nothing more to save
	if err := m.Up(ctx, c); err != nil || saved != 2 {
		t.Errorf("again: saved %d, %v", saved, err)
	}
}

// A Podman that runs alone has a process group of its own: Ctrl-C in the
// terminal, which goes to the terminal's group, does not reach it.
func TestPodmanAlone(t *testing.T) {
	group := func(alone bool) int {
		var out bytes.Buffer
		p := Podman{Path: "/usr/bin/perl", Alone: alone}
		if err := p.Run(context.Background(), nil, &out, io.Discard, "-e", "print getpgrp()"); err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(out.String()))
		if err != nil {
			t.Fatal(out.String())
		}
		return n
	}
	if group(false) != syscall.Getpgrp() || group(true) == syscall.Getpgrp() {
		t.Errorf("groups: %d %d, ours %d", group(false), group(true), syscall.Getpgrp())
	}
}
