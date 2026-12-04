package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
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
	MsgNew    = "kingo-pod: new project"
	MsgBefore = "kingo-pod: before session"
	MsgAfter  = "kingo-pod: after session"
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
// MaxFile, and without what matches kingo's own lines and the lines in
// outOfGit (a course's: Course.OutOfGit). Nothing changed: no commit, and
// no error. go-git works through os.Root here (rootFS): nothing it reads or
// writes lies outside dir.
func Save(dir, message string, now time.Time, outOfGit ...string) (Saved, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Saved{}, err
	}
	defer root.Close()
	fi, err := root.Lstat(".git")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Saved{Why: "this folder has no git"}, nil
	case err != nil:
		return Saved{}, err
	case !fi.IsDir():
		// a worktree or a submodule of git: their .git file names a folder
		// elsewhere, which kingo does not write into
		return Saved{Why: ".git is a file or a link here, not a folder. kingo-pod commits only into the project's own .git folder"}, nil
	}
	dot, err := root.OpenRoot(".git")
	if err != nil {
		return Saved{}, err
	}
	defer dot.Close()
	storage := filesystem.NewStorage(&rootFS{r: dot, path: filepath.Join(dir, ".git")}, cache.NewObjectLRUDefault())
	repo, err := git.Open(storage, &rootFS{r: root, path: dir})
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return Saved{Why: "this folder has no git"}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	if why := busy(dot); why != "" {
		return Saved{Why: why}, nil
	}
	head, err := repo.Head()
	switch {
	case err == nil && head.Name() == plumbing.HEAD:
		return Saved{Why: "git is on no branch here (a detached HEAD)"}, nil
	case err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound):
		return Saved{}, err
	}
	if err := dropBehindLinks(repo, root); err != nil {
		return Saved{}, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return Saved{}, err
	}
	// kingo's own lines, also when an agent took them out of .gitignore
	// after the last start: the conversations and .env stay out of git,
	// and a course's material, which may be behind a password
	for _, p := range slices.Concat(ignored, outOfGit) {
		wt.Excludes = append(wt.Excludes, gitignore.ParsePattern(p, nil))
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
		fi, err := root.Lstat(filepath.FromSlash(path))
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

// dropBehindLinks takes out of git's index the files below a folder that is
// a link now: git itself counts them as deleted (has_symlink_leading_path,
// symlinks.c), while go-git refuses to look through the link and stops the
// whole commit ("leading component is a symlink", worktree_fs.go). The
// commit then has the link in their place, as with git.
func dropBehindLinks(repo *git.Repository, root *os.Root) error {
	idx, err := repo.Storer.Index()
	if err != nil {
		return err
	}
	isLink := map[string]bool{}
	behind := func(name string) bool {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			link, ok := isLink[dir]
			if !ok {
				fi, err := root.Lstat(filepath.FromSlash(dir))
				link = err == nil && fi.Mode()&fs.ModeSymlink != 0
				isLink[dir] = link
			}
			if link {
				return true
			}
		}
		return false
	}
	n := len(idx.Entries)
	idx.Entries = slices.DeleteFunc(idx.Entries, func(e *index.Entry) bool { return behind(e.Name) })
	if len(idx.Entries) == n {
		return nil
	}
	return repo.Storer.SetIndex(idx)
}

// busy says why git is in the middle of something kingo must not commit
// into: a merge, a rebase, a cherry-pick.
func busy(dot *os.Root) string {
	for name, what := range map[string]string{
		"MERGE_HEAD": "a merge", "rebase-merge": "a rebase", "rebase-apply": "a rebase",
		"CHERRY_PICK_HEAD": "a cherry-pick", "REVERT_HEAD": "a revert",
	} {
		if _, err := dot.Lstat(name); err == nil {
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
	return &object.Signature{Name: "kingo-pod", Email: "kingo-pod@localhost", When: now}
}
