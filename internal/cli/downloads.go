package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/frankhuettner/kingo-pod/v2/internal/packed"
	"github.com/frankhuettner/kingo-pod/v2/internal/project"
)

// Where packed files go and come from (part 7m). On Windows, kingo-pod
// runs in Ubuntu (WSL), but the student looks for a file in Windows'
// Downloads folder, and a teammate's file arrives there.

// windowsProfile is how a profile folder of Windows begins: C:\.
var windowsProfile = regexp.MustCompile(`^[A-Za-z]:\\`)

// windowsDownloads is Windows' Downloads folder as Ubuntu sees it
// (/mnt/c/Users/<name>/Downloads), found once per run through Windows'
// interop; "" outside WSL, without interop (it can be off, or slow: 5 s at
// most for all calls), and when the folder is not there. It is the folder
// in the user's profile: a Downloads folder the student moved (to
// OneDrive, to another drive) is a Known Folder whose place only Windows'
// shell knows, and kingo-pod does not follow it there.
func (a *App) windowsDownloads() string {
	a.winOnce.Do(func() {
		if !a.WSL || a.Output == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// /d: without the AutoRun of the registry (conda init, clink), whose
		// output or time would spoil the answer. /u: in UTF-16, for cmd
		// writes the OEM code page into a pipe, and a name such as Jürgen
		// would come out wrong. From one of Ubuntu's folders cmd.exe warns
		// on stderr that it cannot work in a UNC path and works in
		// C:\Windows, which changes nothing here.
		out, err := a.Output(ctx, a.winProgram(ctx, cmdExe), "/d", "/u", "/c", "echo", "%USERPROFILE%")
		profile := lastLine([]byte(windowsText(out)))
		if err != nil || !windowsProfile.MatchString(profile) {
			return
		}
		dir, err := a.Output(ctx, "wslpath", "-u", profile)
		if d := filepath.Join(strings.TrimSpace(string(dir)), "Downloads"); err == nil && filepath.IsAbs(d) && isDir(d) {
			a.winDownloads = d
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
	file, err := a.choose("Which packed file?", a.packedChoices(found))
	if err != nil || file != anotherFile {
		return file, err
	}
	return typed()
}

// anotherFile is the value of "Another file …". Not "": huh's menu starts
// on the entry whose value its answer holds already, "" at first, and the
// newest file must come first.
const anotherFile = "\x00another"

// packedChoices are the entries of the menu for found, and "Another file …".
func (a *App) packedChoices(found []packedFile) []choice {
	choices := make([]choice, 0, len(found)+1)
	for _, f := range found {
		where := ""
		if filepath.Dir(f.path) == a.windowsDownloads() {
			where = ", in Windows' Downloads"
		}
		choices = append(choices, choice{fmt.Sprintf("%s (packed %s%s)", filepath.Base(f.path), a.day(f.about.When), where), f.path})
	}
	return append(choices, choice{"Another file …", anotherFile})
}
