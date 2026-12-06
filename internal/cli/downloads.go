package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// Where packed files go and come from (part 7m). On Windows, kingo-pod
// runs in Ubuntu (WSL), but the student looks for a file in Windows'
// Downloads folder, and a teammate's file arrives there.

// windowsDownloads is Windows' Downloads folder as Ubuntu sees it
// (/mnt/c/Users/<name>/Downloads), found once per run through Windows'
// interop; "" outside WSL, without interop (it can be off, or slow: 2 s at
// most), and when the folder is not there. It is the folder in the user's
// profile: a Downloads folder the student moved (to OneDrive, to another
// drive) is a Known Folder whose place only Windows' shell knows, and
// kingo-pod does not follow it there.
func (a *App) windowsDownloads() string {
	a.winOnce.Do(func() {
		if !a.WSL || a.Output == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		// in a folder Windows can read: in one of Ubuntu's, cmd.exe warns
		// that it cannot use a UNC path
		profile, err := a.Output(ctx, "/mnt/c", "cmd.exe", "/c", "echo", "%USERPROFILE%")
		profile = strings.TrimSpace(profile) // cmd.exe ends with \r\n
		if err != nil || profile == "" || strings.Contains(profile, "%") {
			return
		}
		dir, err := a.Output(ctx, "/mnt/c", "wslpath", "-u", profile)
		if dir = filepath.Join(strings.TrimSpace(dir), "Downloads"); err == nil && filepath.IsAbs(dir) && isDir(dir) {
			a.winDownloads = dir
		}
	})
	return a.winDownloads
}

// downloadsDirs are the folders where a packed file is looked for: the
// student's Downloads in this home, and under WSL Windows' Downloads, each
// once (a home's Downloads may be a link to Windows').
func (a *App) downloadsDirs() []string {
	var out []string
	var seen []os.FileInfo
	for _, d := range []string{filepath.Join(a.Places.Home, "Downloads"), a.windowsDownloads()} {
		fi, err := os.Stat(d) // "": no Windows
		if err != nil || !fi.IsDir() || slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, fi) }) {
			continue
		}
		seen = append(seen, fi)
		out = append(out, d)
	}
	return out
}

// packedFile is a packed file of kingo-pod in a Downloads folder.
type packedFile struct {
	path  string
	about packed.About
}

// packedFiles are the packed files of the course in the Downloads folders,
// newest first, at most ten. Only the newest .zip files are looked into, so
// that a full Downloads folder does not hold up the menu.
func (a *App) packedFiles(course string) []packedFile {
	type zipFile struct {
		path string
		mod  time.Time
	}
	var zips []zipFile
	for _, d := range a.downloadsDirs() {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if !e.Type().IsRegular() || !strings.EqualFold(filepath.Ext(e.Name()), ".zip") {
				continue
			}
			if fi, err := e.Info(); err == nil {
				zips = append(zips, zipFile{filepath.Join(d, e.Name()), fi.ModTime()})
			}
		}
	}
	slices.SortStableFunc(zips, func(x, y zipFile) int { return y.mod.Compare(x.mod) })
	var out []packedFile
	for _, z := range zips[:min(len(zips), 50)] {
		about, err := packed.ReadAbout(z.path)
		if err != nil || about.Course != course {
			continue
		}
		out = append(out, packedFile{z.path, about})
		if len(out) == 10 {
			break
		}
	}
	return out
}

// pickPacked asks which packed file to load into p: one of its course in
// the Downloads folders, or another by its path.
func (a *App) pickPacked(p *project.Project) (string, error) {
	typed := func() (string, error) {
		return a.askText("The packed file", "~/Downloads/"+p.Name+"-….zip", nil)
	}
	found := a.packedFiles(p.Course)
	if len(found) == 0 {
		return typed()
	}
	choices := make([]choice, 0, len(found)+1)
	for _, f := range found {
		where := ""
		if filepath.Dir(f.path) == a.windowsDownloads() {
			where = ", in Windows' Downloads"
		}
		choices = append(choices, choice{fmt.Sprintf("%s (packed %s%s)", filepath.Base(f.path), a.day(f.about.When), where), f.path})
	}
	// not "": huh's menu starts on the entry whose value its answer holds
	// already, "" at first, and the newest file must come first
	const another = "\x00another"
	choices = append(choices, choice{"Another file …", another})
	file, err := a.choose("Which packed file?", choices)
	if err != nil || file != another {
		return file, err
	}
	return typed()
}
