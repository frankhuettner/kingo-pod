// Package apps runs a course's apps in Podman: PostgreSQL, n8n and Langflow
// (plan of step 4; Frank, 1 Dec 2026: "n8n, Langflow, Postgres"). kingo
// starts each container itself, without Compose and without Podman's
// socket, which the sandbox would reach under WSL (Skizze, Runde 34, D).
package apps

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"

	"github.com/pelletier/go-toml/v2"

	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// App is one app kingo can run.
type App struct {
	Name   string // as a course names it: "n8n"
	Label  string // as kingo shows it: "Langflow"
	Port   int    // inside the container, and the standard port on the laptop
	Health string // the address that answers 200 when the app is ready; "" for PostgreSQL
	Data   string // where its volume sits inside the container
	// Item is what the app holds one by one, as the student calls it:
	// "workflow"; "" for none. kingo backs items up, packs them and puts
	// them back one by one, and a course's templates are items.
	Item string
	// Memory is what the app adds to the memory of Podman's machine, in
	// MiB (see MachineMemory).
	Memory int
	// Logs and Noise are tables of the app's database (see Database).
	Logs, Noise []string
	// KeepID: the app runs as user 1000, and under rootless Podman that
	// user must be the student, so that what it writes in files-for-apps/
	// belongs to the student (kingo 1.6; probe 1 of step 4).
	KeepID bool
}

// table holds every app a set may name, PostgreSQL first: the others need
// it.
var table = []App{
	{Name: "postgres", Label: "PostgreSQL", Port: 5432, Data: "/var/lib/postgresql/data", Memory: 2048},
	{Name: "n8n", Label: "n8n", Port: 5678, Health: "/healthz/readiness", Data: "/home/node/.n8n", Item: "workflow", KeepID: true,
		Memory: 512,
		Logs:   []string{ExecutionTables, "insights_raw", "insights_by_period"},
		// what n8n 2.47.7 wrote by itself between two backups (CI run
		// 46858599710): the account's updatedAt, its own trusted source's
		// timestamp; and when an API key was last used, kingo's own at each
		// start (CI run 47027506059): those columns only, so that a key
		// the student makes still counts (code review of step 5)
		Noise: []string{"workflow_statistics", "processed_data", "invalid_auth_token", "user", "trusted_source",
			"user_api_keys.updatedAt", "user_api_keys.lastUsedAt"}},
	{Name: "langflow", Label: "Langflow", Port: 7860, Health: "/health", Data: "/app/data", Item: "flow", KeepID: true,
		Memory: 1536,
		Logs:   []string{"vertex_build", "transaction"},
		// Langflow 1.13.2 (CI runs 46858599710, 46860816784): its key's
		// last use, its scheduler's leases, and its examples, which it
		// makes anew at each start, with new IDs; they belong to no user.
		// A flow's time alone does not count.
		Noise: []string{"apikey", "user", "trigger_lease", `flow.user_id=\N`, "flow.updated_at"}},
}

// ItemApps are the apps that hold items (see App.Item).
var ItemApps = itemApps()

func itemApps() []string {
	var out []string
	for _, a := range table {
		if a.Item != "" {
			out = append(out, a.Name)
		}
	}
	return out
}

// ItemWord is what the app app holds one by one: "workflow".
func ItemWord(app string) string { a, _ := Lookup(app); return a.Item }

// Lookup is the app called name.
func Lookup(name string) (App, bool) {
	i := slices.IndexFunc(table, func(a App) bool { return a.Name == name })
	if i < 0 {
		return App{}, false
	}
	return table[i], true
}

// Image is an app's image: by digest, so that every laptop runs the same.
type Image struct {
	Repo   string `toml:"repo"`
	Tag    string `toml:"tag"` // only to show; the digest decides
	Digest string `toml:"digest"`
}

// Ref names the image for Podman. Tag and digest together are not taken
// by every Podman ("both a tag and digest"), so only the digest.
func (i Image) Ref() string { return i.Repo + "@" + i.Digest }

//go:embed apps.toml
var setsTOML []byte

var sets map[string]map[string]Image

func init() {
	if err := toml.Unmarshal(setsTOML, &sets); err != nil {
		panic("apps.toml: " + err.Error())
	}
	for v, set := range sets {
		if _, err := version.Compare(v, v); err != nil {
			panic("apps.toml: " + err.Error())
		}
		if _, ok := set["postgres"]; !ok {
			panic(fmt.Sprintf("apps.toml: set %s has no postgres", v))
		}
		for name := range set {
			if _, ok := Lookup(name); !ok {
				panic(fmt.Sprintf("apps.toml: set %s has %s, which kingo-pod cannot run", v, name))
			}
		}
	}
}

// Sets are the sets of app versions this kingo knows, oldest first.
func Sets() []string {
	return slices.SortedFunc(maps.Keys(sets), func(a, b string) int {
		c, _ := version.Compare(a, b) // init checked them
		return c
	})
}

// Latest is the newest set this kingo knows.
func Latest() string { s := Sets(); return s[len(s)-1] }

// Choosable are the apps a course may choose with the set from, in the
// order they start; PostgreSQL always comes along. A later set may bring
// more apps, so the set decides, not this kingo.
func Choosable(from string) []string {
	var out []string
	for _, a := range table {
		if _, ok := sets[from][a.Name]; ok && a.Name != "postgres" {
			out = append(out, a.Name)
		}
	}
	return out
}

// HasSet reports whether this kingo knows the set from.
func HasSet(from string) bool { _, ok := sets[from]; return ok }

// Course is what kingo needs of a course to run its apps.
type Course struct {
	Name   string   // as kingo keeps it: "abp-fmba-2027", or "abp-fmba-2027-preview"
	Offset int      // port-offset
	On     []string // the chosen apps, without PostgreSQL
	From   string   // the set of versions
	Dir    string   // the course's project: files-for-apps/ is in it
	Keys   []Key    // the project's keys for the apps
	// Data is the course's course-data/, as kingo keeps the course: its
	// tables for classroom. "" for none.
	Data string
	// Templates is the course's app-templates/, its workflows and flows
	// for the apps; Version the course's version, which a template's copy
	// beside the student's names. "" for none.
	Templates, Version string
}

// Key is a key of the project that apps get: in n8n a credential, in
// Langflow a global variable, each named by its kind (Skizze, "Keys für
// Langflow und n8n").
type Key struct {
	Kind  string   // "openrouter", "anthropic"
	Value string   //
	Apps  []string // which apps get it: "n8n", "langflow"
}

// Apps are PostgreSQL and the chosen apps, in the order they start.
func (c Course) Apps() []App {
	var out []App
	for _, a := range table {
		if a.Name == "postgres" || slices.Contains(c.On, a.Name) {
			out = append(out, a)
		}
	}
	return out
}

// Image is the image of app in the course's set.
func (c Course) Image(app string) (Image, error) {
	set, ok := sets[c.From]
	if !ok {
		return Image{}, fmt.Errorf("the course %s needs the app versions of kingo-pod %s, and this kingo-pod does not know them. Get a newer kingo-pod with: kp update", c.Name, c.From)
	}
	return set[app], nil
}

// Container is the name of the container of app: "kingo-abp-fmba-2027-n8n".
// A course's preview gets its own containers and data this way.
func (c Course) Container(app string) string { return "kingo-pod-" + c.Name + "-" + app }

// Volume is the name of app's data: the same as its container's.
func (c Course) Volume(app string) string { return c.Container(app) }

// Network is the course's own network, in which the apps find PostgreSQL
// by the name of its container.
func (c Course) Network() string { return "kingo-pod-" + c.Name }

// HostPort is where app answers on the laptop: its standard port plus the
// course's offset, so that two courses do not take the same ports (Skizze,
// "Ports").
func (c Course) HostPort(a App) int { return a.Port + c.Offset }

// Ports are the ports on the laptop of every app kingo can run, for a
// course with offset.
func Ports(offset int) []int {
	var out []int
	for _, a := range table {
		out = append(out, a.Port+offset)
	}
	return out
}

// MaxOffset keeps every port under 32768, below the ports the system hands
// out by itself.
var MaxOffset = 32767 - slices.MaxFunc(table, func(a, b App) int { return a.Port - b.Port }).Port

// OffsetFor is the port-offset kingo course new proposes: the year in the
// course's name, else year, plus the place of its first letter in the
// alphabet (Skizze, "Ports": abp-fmba-2027 gets 2028, its Langflow 9888).
func OffsetFor(name string, year int) int {
	for i := 0; i+4 <= len(name); i++ {
		if name[i] == '2' && name[i+1] == '0' && isDigit(name[i+2]) && isDigit(name[i+3]) &&
			(i+4 == len(name) || !isDigit(name[i+4])) && (i == 0 || !isDigit(name[i-1])) {
			year = 2000 + int(name[i+2]-'0')*10 + int(name[i+3]-'0')
			break
		}
	}
	return year + int(name[0]-'a') + 1
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }
