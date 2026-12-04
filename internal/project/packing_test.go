package project

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPackable(t *testing.T) {
	for name, want := range map[string]bool{"notes.md": true, "ai-briefing/team/x.md": true, "ai-skills/team/s/SKILL.md": true, "kingo-saved/a.md": true,
		"course-material/w.md": false, "ai-briefing/from-kingo-pod/x.md": false, "ai-skills/from-kingo-pod/s/SKILL.md": false, "ai-memory/notes.md": false,
		"ai-sessions/claude/x.jsonl": false, "AGENTS.md": false, ".git/config": false, "../x": false, ".claude/settings.json": false,
		".env": false, "sub/.env.local": false, "data/course-material/x.md": true} {
		if Packable(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

func incoming(files map[string]string) []Incoming {
	var out []Incoming
	for _, name := range slices.Sorted(maps.Keys(files)) {
		body := files[name]
		out = append(out, Incoming{Name: name, Exec: strings.HasSuffix(name, ".sh"), Read: func() ([]byte, error) { return []byte(body), nil }})
	}
	return out
}

func TestTake(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	put(t, dir, map[string]string{"same.md": "same", "mine.md": "my version", "keep.md": "not in the packed file", "AGENTS.md": "this project's"})
	os.Symlink(outside, filepath.Join(dir, "linked"))
	before, _ := os.Stat(filepath.Join(dir, "same.md"))
	now := time.Date(2027, 3, 2, 11, 40, 0, 0, time.Local)
	got, err := Take(dir, incoming(map[string]string{"same.md": "same", "mine.md": "the team's version", "new/run.sh": "echo",
		"linked/x.md": "through a link", "AGENTS.md": "another project's", "ai-memory/notes.md": "theirs"}), now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Wrote, []string{"linked/x.md", "mine.md", "new/run.sh"}) || !slices.Equal(got.Saved, []string{"mine.md"}) || got.Dir != "kingo-saved/2027-03-02-114000" {
		t.Errorf("%+v", got)
	}
	for name, want := range map[string]string{"mine.md": "the team's version", "kingo-saved/2027-03-02-114000/mine.md": "my version",
		"keep.md": "not in the packed file", "AGENTS.md": "this project's", "linked/x.md": "through a link"} {
		if got := text(t, dir, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if after, _ := os.Stat(filepath.Join(dir, "same.md")); !os.SameFile(before, after) {
		t.Error("the same file was written anew")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "new/run.sh")); fi.Mode().Perm()&0o111 == 0 {
		t.Error("run.sh does not run")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("written through the link: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "ai-memory/notes.md")); err == nil {
		t.Error("the AI's memory came from the packed file")
	}
	// a folder where the packed file has a file
	os.MkdirAll(filepath.Join(dir, "dir.md"), 0o755)
	if _, err := Take(dir, incoming(map[string]string{"dir.md": "x"}), now); err == nil || !strings.Contains(err.Error(), "dir.md is a folder in the project") {
		t.Errorf("folder: %v", err)
	}
}
