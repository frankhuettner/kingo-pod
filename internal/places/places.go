// Package places knows where kingo keeps its files. kingo uses the usual
// XDG places, on macOS too, so that it sits where other terminal tools sit
// (Skizze, "Orte"; Frank, 29 Nov 2026: usual places unless there is a reason).
package places

import (
	"errors"
	"os"
	"path/filepath"
)

// Places are kingo's own folders; the parents (~/.config, ~/.local/share …)
// are not. kingo 1.x uses two of them too (~/.config/kingo for its keys,
// ~/.local/share/kingo for nono and its browser), so kingo 2 touches only
// its own files in those two.
type Places struct {
	Home   string // the user's home folder
	Bin    string // ~/.local/bin: the program kingo
	Config string // ~/.config/kingo: settings.toml, keys.toml, course-keys/
	Share  string // ~/.local/share/kingo: fixed copies of the agents, projects.toml, data per course
	State  string // ~/.local/state/kingo: log, last project, locks
	Cache  string // ~/.cache/kingo: downloads; the agents' temp files and caches, per project
}

// From builds the places from a home folder and the environment. An XDG
// variable counts only when it holds an absolute path; the XDG Base
// Directory Specification says a relative path "should" be ignored.
func From(home string, getenv func(string) string) (Places, error) {
	if home == "" || !filepath.IsAbs(home) {
		return Places{}, errors.New("kingo-pod cannot find your home folder")
	}
	home = filepath.Clean(home)
	xdg := func(name string, fallback ...string) string {
		if v := getenv(name); v != "" && filepath.IsAbs(v) {
			return filepath.Clean(v)
		}
		return filepath.Join(append([]string{home}, fallback...)...)
	}
	return Places{
		Home:   home,
		Bin:    filepath.Join(home, ".local", "bin"),
		Config: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "kingo-pod"),
		Share:  filepath.Join(xdg("XDG_DATA_HOME", ".local", "share"), "kingo-pod"),
		State:  filepath.Join(xdg("XDG_STATE_HOME", ".local", "state"), "kingo-pod"),
		Cache:  filepath.Join(xdg("XDG_CACHE_HOME", ".cache"), "kingo-pod"),
	}, nil
}

// Current returns the places of the user running kingo.
func Current() (Places, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Places{}, errors.New("kingo-pod cannot find your home folder")
	}
	return From(home, os.Getenv)
}

// Courses is where kingo keeps the courses, unpacked: one folder per
// course, in it one per version (plan of step 3, "Wo was liegt").
func (p Places) Courses() string { return filepath.Join(p.Share, "courses") }

// Course holds the versions of the course name kingo keeps.
func (p Places) Course(name string) string { return filepath.Join(p.Courses(), name) }

// CourseLock lets one kingo at a time ask the server of the course name.
func (p Places) CourseLock(name string) string {
	return filepath.Join(p.State, "courses", name+".lock")
}

// CourseDownloads holds course files while kingo gets and checks them.
func (p Places) CourseDownloads() string { return filepath.Join(p.Cache, "courses") }

// CoursesFile lists the courses kingo installed, with their addresses,
// keys and passwords: beside the keys, readable by the student only (plan
// of step 3, "Wo was liegt").
func (p Places) CoursesFile() string { return filepath.Join(p.Config, "courses.toml") }

// CourseState is what kingo found when it last asked the server of the
// course name for a new file (plan of step 3, "Wo was liegt").
func (p Places) CourseState(name string) string {
	return filepath.Join(p.State, "courses", name+".toml")
}

// Written is the list of the files kingo wrote from a course into the
// project id, with their SHA-256: outside the project, so that no agent
// can make kingo delete the student's files.
func (p Places) Written(id string) string { return filepath.Join(p.WrittenLists(), id+".toml") }

// WrittenLists holds those lists, one per project.
func (p Places) WrittenLists() string { return filepath.Join(p.Share, "written") }

// Preview is the preview project of kingo course preview for the course
// name: in the home folder, where a teacher looks at it as a student would
// look at a course's project (Skizze, "Kurs machen").
func (p Places) Preview(name string) string { return filepath.Join(p.Home, "kingo-pod-preview", name) }

// Program is the path of the kingo program itself.
func (p Places) Program() string { return filepath.Join(p.Bin, "kp") }

// Programs holds the fixed copies of nono, Claude Code and OpenCode, one
// folder per version. Not straight in Share: kingo 1.x keeps its own nono in
// ~/.local/share/kingo/nono/ and deletes every other version it finds there.
func (p Places) Programs() string { return filepath.Join(p.Share, "programs") }

// SettingsFile holds what `kingo setup` changes. It never holds keys.
func (p Places) SettingsFile() string { return filepath.Join(p.Config, "settings.toml") }

// KeysFile holds the keys, readable by the user only.
func (p Places) KeysFile() string { return filepath.Join(p.Config, "keys.toml") }

// ModelsFile holds the models the student chose for their keys (part 7q),
// beside the keys, where no agent reaches it.
func (p Places) ModelsFile() string { return filepath.Join(p.Config, "models.toml") }

// ModelsLock is held while kp changes ModelsFile.
func (p Places) ModelsLock() string { return filepath.Join(p.State, "models.lock") }

// ProjectsFile lists the projects kingo knows.
func (p Places) ProjectsFile() string { return filepath.Join(p.Share, "projects.toml") }

// LogFile is kingo's log. It holds command names and results, never keys.
func (p Places) LogFile() string { return filepath.Join(p.State, "kingo-pod.log") }

// CourseKey holds a teacher's signing key for the course name, readable by
// the user only. Never in the course folder, which often sits in git; in a
// folder of its own, because kingo 1.x reads ~/.config/kingo/*.key (plan of
// step 3, "Wo was liegt").
func (p Places) CourseKey(name string) string {
	return filepath.Join(p.CourseKeys(), name+".key")
}

// CourseKeys holds the teachers' signing keys.
func (p Places) CourseKeys() string { return filepath.Join(p.Config, "course-keys") }

// AppsSecrets holds the passwords and keys of the apps of the course name,
// made on this laptop: beside the keys, where the sandbox grants nothing
// (plan of step 4, "Geheimnisse").
func (p Places) AppsSecrets(name string) string {
	return filepath.Join(p.AppsSecretsDir(), name+".toml")
}

// AppsSecretsDir holds the secrets of every course's apps.
func (p Places) AppsSecretsDir() string { return filepath.Join(p.Config, "apps") }

// Backups holds the backups of the course name: under backups/, not
// directly in Share as the Skizze had it, where a course could share its
// name with one of kingo's own folders (plan of step 4, gap 1). The
// sandbox grants nothing here.
func (p Places) Backups(name string) string { return filepath.Join(p.Share, "backups", name) }

// BackupsOfProjects holds the backups of the projects without a course
// (part 7o), each in a folder named by the project's ID, so that two such
// projects never share them: in backups/projects/, which no course can
// take, for "projects" is one of kingo-pod's commands (course.CheckName).
func (p Places) BackupsOfProjects() string { return p.Backups("projects") }

// ProjectBackups holds the backups of the project id, one without a
// course. kingo-pod reaches it only through App.ownBackups, which checks
// the ID (project.ValidID): "" would name the folder of them all.
func (p Places) ProjectBackups(id string) string { return filepath.Join(p.BackupsOfProjects(), id) }

// AppsLock lets one kingo at a time start or stop apps: one for all
// courses, because only one course's apps run at a time.
func (p Places) AppsLock() string { return filepath.Join(p.State, "apps", "lock") }

// AppsTemp holds the apps' environment for the moment Podman reads it.
func (p Places) AppsTemp() string { return filepath.Join(p.State, "apps", "tmp") }
