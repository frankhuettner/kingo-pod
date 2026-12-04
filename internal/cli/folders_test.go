package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSplitFolders(t *testing.T) {
	for _, c := range []struct {
		args              []string
		want              string
		read, write, rest []string
	}{
		{nil, "", nil, nil, nil},
		{[]string{"~/p"}, "~/p", nil, nil, nil},
		{[]string{"~/p", "--read", "~/a", "--write=~/b", "-p", "hi"}, "~/p", []string{"~/a"}, []string{"~/b"}, []string{"-p", "hi"}},
		{[]string{"--read=~/a", "--read", "~/c", "~/p", "--continue"}, "~/p", []string{"~/a", "~/c"}, nil, []string{"--continue"}},
		{[]string{"-p", "--read", "x"}, "", nil, nil, []string{"-p", "--read", "x"}},
		// after the folder, a word is the agent's (OpenCode's run)
		{[]string{"~/p", "run", "hello"}, "~/p", nil, nil, []string{"run", "hello"}},
	} {
		want, read, write, rest, err := splitFolders(c.args)
		if err != nil || want != c.want || !slices.Equal(read, c.read) || !slices.Equal(write, c.write) || !slices.Equal(rest, c.rest) {
			t.Errorf("%q: %q %q %q %q %v", c.args, want, read, write, rest, err)
		}
	}
	for _, args := range [][]string{{"--read"}, {"--write", "-p"}, {"--read="}, {"~/p", "--write", ""}} {
		if _, _, _, _, err := splitFolders(args); err == nil || !strings.Contains(err.Error(), "needs a folder") {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// kc --read and --write: nono opens the folders, Claude Code gets them
// with --add-dir and a note, and may not edit the one to read.
func TestKcMoreFolders(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	notes := filepath.Join(l.places.Home, "notes")
	out := filepath.Join(l.places.Home, "out")
	os.MkdirAll(notes, 0o755)
	os.MkdirAll(out, 0o755)
	l.env["KINGO_DRY_RUN"] = "1"
	r := l.run("", "kpc", "~/projects/practice", "--read", "~/notes", "--write=~/out", "-p", "hello")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.err)
	}
	contains(t, "kpc", r.out, "--add-dir="+notes+" --add-dir="+out+" --append-system-prompt ", "-p hello")
	p := readJSON(t, profileFile(t, l, "kingo-claude-course-key"))
	fs := p["filesystem"].(map[string]any)
	if !slices.Contains(fs["read"].([]any), any(notes)) || !slices.Contains(fs["allow"].([]any), any(out)) || slices.Contains(fs["allow"].([]any), any(notes)) {
		t.Errorf("profile filesystem %v", fs)
	}
	s := readJSON(t, filepath.Join(agentDir(t, l, "claude"), "kingo-settings.json"))
	deny := s["permissions"].(map[string]any)["deny"].([]any)
	if !slices.Contains(deny, any("Edit(/"+notes+"/**)")) || slices.Contains(deny, any("Edit(/"+out+"/**)")) {
		t.Errorf("deny %v", deny)
	}

	// ko: OpenCode reads the note from a file, and may not edit ~/notes
	r = l.run("", "kpo", dir, "--read", "~/notes", "--write", "~/out")
	if r.code != 0 {
		t.Fatalf("kpo: %d %s", r.code, r.err)
	}
	cfg := agentDir(t, l, "opencode")
	conf := readJSON(t, filepath.Join(cfg, "opencode.json"))
	if ins := conf["instructions"].([]any); !slices.Contains(ins, any(filepath.Join(cfg, "kingo-start.md"))) {
		t.Errorf("instructions %v", ins)
	}
	note, _ := os.ReadFile(filepath.Join(cfg, "kingo-start.md"))
	contains(t, "note", string(note), "To read only: "+notes+".", "To read and change: "+out+". kingo-pod keeps no copy")
	perms, _ := json.Marshal(conf["permissions"])
	if !strings.Contains(string(perms), `{"action":"edit","effect":"deny","resource":"`+notes+`/*"}`) {
		t.Errorf("permissions %s", perms)
	}

	// each folder once: twice to read, and to read and to write
	r = l.run("", "kpc", dir, "--read", "~/notes", "--write", "~/out", "--read", "~/out", "--read", "~/notes")
	if r.code != 0 || strings.Count(r.out, "--add-dir=") != 2 {
		t.Errorf("twice: %d %s\n%s", r.code, r.err, r.out)
	}
	fs = readJSON(t, profileFile(t, l, "kingo-claude-course-key"))["filesystem"].(map[string]any)
	if n := strings.Count(fmt.Sprint(fs["read"]), notes); n != 1 || slices.Contains(fs["read"].([]any), any(out)) {
		t.Errorf("read %v", fs["read"])
	}

	// the rules
	for args, want := range map[string]string{
		"--read ~/projects/practice/x": "is in the project practice already",
		"--write ~/projects":           "holds the project practice",
		"--read ~/.ssh":                "hidden folder",
		"--write ~/gone":               "there is no folder",
	} {
		os.MkdirAll(filepath.Join(dir, "x"), 0o755)
		os.MkdirAll(filepath.Join(l.places.Home, ".ssh"), 0o700)
		r := l.run("", append([]string{"kpc", dir}, strings.Fields(args)...)...)
		if r.code == 0 || !strings.Contains(r.err, want) {
			t.Errorf("%s: %d %s", args, r.code, r.err)
		}
	}
	// a folder of commands: to read, fine; to write, no
	bin := filepath.Join(l.places.Home, "tools", "bin")
	os.MkdirAll(bin, 0o755)
	l.env["PATH"] = bin + ":/usr/bin"
	if r = l.run("", "kpc", dir, "--read", "~/tools"); r.code != 0 {
		t.Errorf("--read ~/tools: %d %s", r.code, r.err)
	}
	if r = l.run("", "kpc", dir, "--write", "~/tools"); r.code == 0 || !strings.Contains(r.err, "a folder where your terminal finds its commands") {
		t.Errorf("--write ~/tools: %d %s", r.code, r.err)
	}
	// another project: to read, fine; to write, no
	other := newProject(t, l, "other")
	if r = l.run("", "kpc", dir, "--read", other); r.code != 0 {
		t.Errorf("--read other: %d %s", r.code, r.err)
	}
	if r = l.run("", "kpc", dir, "--write", other); r.code == 0 || !strings.Contains(r.err, "is or holds the kingo-pod project other") {
		t.Errorf("--write other: %d %s", r.code, r.err)
	}
}

// A project's own folders: kept, at each start; one that is gone is left
// out with a word.
func TestProjectFolders(t *testing.T) {
	l := newLaptop(t)
	dir := practice(t, l)
	data := filepath.Join(l.places.Home, "data")
	os.MkdirAll(data, 0o755)
	a, said := l.app()
	list := projects(t, l)
	p := list.ByID(list.Projects[0].ID)
	if err := a.addFolder(list, p, "~/data", true); err != nil {
		t.Fatal(err)
	}
	contains(t, "add", said.String(), "✓ The agents of practice may read and change ~/data at each start. kingo-pod keeps no copy of this folder, because its commits and undo reach only the project.")
	if got := projects(t, l).Projects[0].Folders; len(got) != 1 || got[0].Dir != data || !got[0].Write {
		t.Fatalf("folders %+v", got)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	r := l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.out, "--add-dir="+data) {
		t.Errorf("kpc: %d %s\n%s", r.code, r.err, r.out)
	}
	delete(l.env, "KINGO_DRY_RUN")
	l.cwd = dir
	if got := l.run("", "status").out; !strings.Contains(got, "  Folders    ~/data (read and write)\n") {
		t.Errorf("status:\n%s", got)
	}
	l.env["KINGO_DRY_RUN"] = "1"
	os.RemoveAll(data)
	r = l.run("", "kpc", dir)
	if r.code != 0 || !strings.Contains(r.err, "! kingo-pod leaves out ~/data, because there is no folder") || strings.Contains(r.out, "--add-dir") {
		t.Errorf("gone: %d %s\n%s", r.code, r.err, r.out)
	}
}
