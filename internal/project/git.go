package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// kingo commits with go-git: students need no git of their own (Skizze,
// "Projekt-Ordner").
const (
	// MaxFile: GitHub warns at 50 MB and refuses a file over 100 MB
	// (docs.github.com, "About large files on GitHub"). Such a file stays
	// out of kingo's commits (plan of step 2, 2d).
	MaxFile = 50 << 20
	// MaxCommit: more than this in one commit, and kingo does not commit,
	// so that a folder of videos does not fill the disk a second time in .git.
	MaxCommit = 500 << 20
)

// The messages of kingo's commits (plan of step 2).
const (
	MsgNew    = "kingo: new project"
	MsgBefore = "kingo: before session"
	MsgAfter  = "kingo: after session"
)

// Saved is what a commit did.
type Saved struct {
	Hash    string   // the new commit; "" when there was none
	LeftOut []string // files over MaxFile, by path in the project
	Why     string   // why there is no commit, in the student's words; "" when nothing changed
}

// HasGit reports whether dir is the top of a git repository.
func HasGit(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// GitAbove is the folder above dir, below home, that holds a git
// repository, or "". There kingo neither starts git nor commits: a commit
// would take the other files of that repository along.
func GitAbove(dir, home string) string {
	for d := filepath.Dir(dir); d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		if HasGit(d) {
			return d
		}
	}
	return ""
}

// Init starts git in dir.
func Init(dir string) error {
	_, err := git.PlainInit(dir, false)
	return err
}

// Save commits what changed in dir, as .gitignore says, without files over
// MaxFile. Nothing changed: no commit, and no error.
func Save(dir, message string, now time.Time) (Saved, error) {
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{EnableDotGitCommonDir: true})
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return Saved{Why: "this folder has no git"}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	if why := busy(dir); why != "" {
		return Saved{Why: why}, nil
	}
	head, err := repo.Head()
	switch {
	case err == nil && head.Name() == plumbing.HEAD:
		return Saved{Why: "git is on no branch here (a detached HEAD)"}, nil
	case err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound):
		return Saved{}, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return Saved{}, err
	}
	status, err := wt.Status()
	if err != nil {
		return Saved{}, err
	}
	var out Saved
	var total int64
	for path, st := range status {
		if st.Worktree == git.Unmodified || st.Worktree == git.Deleted {
			continue
		}
		fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() > MaxFile {
			out.LeftOut = append(out.LeftOut, path)
			continue
		}
		total += fi.Size()
	}
	slices.Sort(out.LeftOut)
	if total > MaxCommit {
		out.Why = fmt.Sprintf("the new and changed files have %d MB together. Put large files into a folder and add its name to .gitignore", total>>20)
		return out, nil
	}
	for _, path := range out.LeftOut {
		wt.Excludes = append(wt.Excludes, gitignore.ParsePattern("/"+escape(path), nil))
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return out, err
	}
	hash, err := wt.Commit(message, &git.CommitOptions{Author: author(repo, now)})
	if errors.Is(err, git.ErrEmptyCommit) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Hash = hash.String()
	return out, nil
}

// busy says why git is in the middle of something kingo must not commit
// into: a merge, a rebase, a cherry-pick.
func busy(dir string) string {
	gitDir := filepath.Join(dir, ".git")
	if fi, err := os.Stat(gitDir); err != nil || !fi.IsDir() {
		return ""
	}
	for name, what := range map[string]string{
		"MERGE_HEAD": "a merge", "rebase-merge": "a rebase", "rebase-apply": "a rebase",
		"CHERRY_PICK_HEAD": "a cherry-pick", "REVERT_HEAD": "a revert",
	} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); err == nil {
			return "git is in the middle of " + what + " here"
		}
	}
	return ""
}

// escape makes a path a gitignore pattern that matches only itself.
func escape(path string) string {
	var b strings.Builder
	for _, r := range path {
		if strings.ContainsRune(`\*?[`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// author is the student, as git knows them, or kingo.
func author(repo *git.Repository, now time.Time) *object.Signature {
	if cfg, err := repo.ConfigScoped(config.SystemScope); err == nil && cfg.User.Name != "" && cfg.User.Email != "" {
		return &object.Signature{Name: cfg.User.Name, Email: cfg.User.Email, When: now}
	}
	return &object.Signature{Name: "kingo", Email: "kingo@localhost", When: now}
}
