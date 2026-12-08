// Package apps runs a course's apps in Podman: PostgreSQL, n8n and Langflow
// (plan of step 4; Frank, 1 Dec 2026: "n8n, Langflow, Postgres"). kingo
// starts each container itself, without Compose and without Podman's
// socket, which the sandbox would reach under WSL (Skizze, Runde 34, D).
package apps

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/skkgsb/kingo-pod/v2/internal/keys"
	"github.com/skkgsb/kingo-pod/v2/internal/version"
)

// App is one app kingo can run.
type App struct {
	Name  string // as a course names it: "n8n"
	Label string // as kingo shows it: "Langflow"
	// Port is inside the container, and the standard port on the laptop;
	// 0: the app publishes nothing (n8n's runners, plan of step 6).
	Port   int
	Health string // the address that answers 200 when the app is ready; "" for PostgreSQL
	Page   string // where the browser opens the app; "": its root (Qdrant: its dashboard)
	Data   string // where its volume sits inside the container; "": no volume
	// Item is what the app holds one by one, as the student calls it:
	// "workflow"; "" for none. kingo backs items up, packs them and puts
	// them back one by one, and a course's templates are items.
	Item string
	// Memory is what the app adds to the memory of Podman's machine, in
	// MiB (see MachineMemory).
	Memory int
	// Logs, Noise and Skip are tables of the app's database (see Database).
	Logs, Noise, Skip []string
	// Stop is how many seconds Podman gives the app to stop before it ends
	// it, in kingo's own stops and as the container's --stop-timeout (for
	// a podman stop by hand); 0: 10.
	// Mail's 60 are longer than its SMTP timeout (30 s), so that it
	// finishes the mail it is sending
	// (images/mailbox-postgres-sync/Dockerfile); Langflow's 30 let it end
	// its startup work (part 7g).
	Stop int
	// KeepID is the user the app runs as, "uid:gid". Under rootless Podman
	// that user must be the student, so that what it writes in the project
	// belongs to the student (kingo 1.6; probe 1 of step 4). "": as the
	// image says.
	KeepID string
	// Folder is a folder of the project the app works in, and where the
	// app sees it: "notebooks:/home/jovyan/work"; files-for-apps/ for n8n
	// and Langflow; "": none.
	Folder string
	// CourseFolder is a folder of the course the app reads, read-only, and
	// where it sees it: "mail-case:/opt/case"; "": none. A course holds it
	// as one of its parts (course.Parts).
	CourseFolder string
	// Classroom are the tables the app keeps in classroom that change by
	// themselves, which a backup does not count. Set: the app lives in
	// classroom, and kingo-pod sets it up again once classroom came back.
	Classroom []string
	// Disk is what the app's image takes on the disk, in MB, as Podman
	// reports it (CI run 47437201293): for what kp status and kp doctor
	// say before the download (plan of step 6, part 6i).
	Disk int
	// With is the app this one comes along with: it starts when that one
	// is on, and a course does not name it (a sidecar). "": none.
	With string
	// DB: the app keeps its data in its own database of PostgreSQL, named
	// as the app. A backup dumps it, and kp undo brings it back.
	DB bool
	// Keys: the app gets the project's keys for models (Skizze, "Keys für
	// Langflow und n8n"). Never an app in which the agent can run code.
	Keys bool
	// Anew says what starting the app anew means, as the student reads it
	// in kp undo ("an empty n8n: …"); Holds what kp undo brings back of it
	// ("workflows and credentials"). "": kp undo does not offer it.
	Anew, Holds string
	// Secrets are the app's own passwords and keys, which kingo makes on
	// this laptop (see Secrets.App).
	Secrets []Secret
	// Variants are the app with other packages, by name, each an image of
	// its own (plan of step 6, part 6m; Frank, 5 Dec: "Varianten einer
	// App"). A course chooses one in [apps] variants; a set holds its image
	// as "app:variant". The app stays the same app: its name, port, secrets
	// and hooks.
	Variants map[string]Variant
}

// Variant is what a variant of an app changes: what it brings, its memory
// and its disk (see App).
type Variant struct {
	About        string // as a teacher reads it: "Python with TensorFlow …"
	Memory, Disk int
}

// Secret is one of an app's own passwords or keys.
type Secret struct {
	Name  string // in the secrets file: "auth-token"
	Named string // as the student reads it: "the token of n8n's runners"
	// Login: a password the student types, which an app wants with a
	// capital letter and a digit (CloudBeaver's, as n8n's)
	Login bool
}

// table holds every app a set may name, PostgreSQL first: the others need
// it. New apps come at the end only: an app's address in the course's
// network follows its place here (see Manager.network). A sidecar comes
// after its app.
var table = []App{
	{Name: "postgres", Label: "PostgreSQL", Port: 5432, Data: "/var/lib/postgresql/data", Memory: 2048, Disk: 479},
	{Name: "n8n", Label: "n8n", Port: 5678, Health: "/healthz/readiness", Data: "/home/node/.n8n", Item: "workflow",
		KeepID: "1000:1000", Folder: FilesForApps + ":/" + FilesForApps, DB: true, Keys: true, Memory: 512, Disk: 1300,
		Anew: "an empty n8n: your workflows and credentials go", Holds: "workflows and credentials",
		// insights_*: n8n's counts of its runs, with insights_metadata
		// since 2.47 (CI run 47408713886)
		Logs: []string{ExecutionTables, "insights_*"},
		// what n8n 2.47.7 wrote by itself between two backups (CI run
		// 46858599710): the account's updatedAt, its own trusted source's
		// timestamp; and when an API key was last used, kingo's own at each
		// start (CI run 47027506059): those columns only, so that a key
		// the student makes still counts (code review of step 5)
		// workflow_statistics_delta: the counts n8n keeps after each run,
		// some time after it (CI run 47405632701)
		Noise: []string{"workflow_statistics", "workflow_statistics_delta", "processed_data", "invalid_auth_token", "user", "trusted_source",
			"user_api_keys.updatedAt", "user_api_keys.lastUsedAt"}},
	{Name: "langflow", Label: "Langflow", Port: 7860, Health: "/health", Data: "/app/data", Item: "flow",
		KeepID: "1000:1000", Folder: FilesForApps + ":/" + FilesForApps, DB: true, Keys: true, Memory: 1536, Disk: 2660,
		Anew: "an empty Langflow: your flows go", Holds: "flows and variables",
		// right after its start Langflow ends its startup work before it
		// stops, longer than 10 s: Podman killed it at a down straight
		// after an up (CI run 47605223356); a usual stop takes 1–3 s
		Stop: 30,
		Logs: []string{"vertex_build", "transaction"},
		// Langflow 1.13.2 (CI runs 46858599710, 46860816784): its key's
		// last use, its scheduler's leases, and its examples, which it
		// makes anew at each start, with new IDs; they belong to no user.
		// A flow's time alone does not count.
		Noise: []string{"apikey", "user", "trigger_lease", `flow.user_id=\N`, "flow.updated_at"}},
	// n8n's Code node runs here, not in n8n (external mode; part 6b): code
	// that broke out of its sandbox would find n8n's database and the key
	// of its credentials there (n8n Docs, "Set up task runners"). Here its
	// files and environment hold no secret but this token. It shares the
	// course's network, as the Code node did inside n8n. With Python and
	// solvers (images/n8n-runners-highs-pyomo-pulp).
	{Name: "n8n-runners", Label: "n8n code runner", With: "n8n", Memory: 512, Disk: 940,
		Secrets: []Secret{{Name: "auth-token", Named: "the token between n8n and its runners"}}},
	// the course's database of vectors (part 6d; qdrant.go); /readyz
	// answers without the key (Qdrant's source, src/actix/mod.rs)
	{Name: "qdrant", Label: "Qdrant", Port: 6333, Health: "/readyz", Page: "/dashboard", Data: "/qdrant/storage", Memory: 512, Disk: 199,
		Anew: "an empty Qdrant: your collections go", Holds: "collections",
		Secrets: []Secret{{Name: "api-key", Named: "the key for Qdrant"}}},
	// the course's SQL workbench in the browser (part 6e; cloudbeaver.go);
	// its workspace holds settings and saved queries, the data stays in
	// PostgreSQL, so no backup takes it
	{Name: "cloudbeaver", Label: "CloudBeaver", Port: 8978, Health: "/", Data: "/opt/cloudbeaver/workspace", Memory: 768, Disk: 709,
		Secrets: []Secret{{Name: "password", Named: "your password for CloudBeaver", Login: true}}},
	// notebooks in Python and Julia for optimization, the agent's way in
	// through jupyter-mcp (part 6f; jupyter.go); the notebooks live in the
	// project, so git, backups and packed files hold them; /api answers
	// without the token
	{Name: "jupyter", Label: "Jupyter", Port: 8888, Health: "/api", Page: "/lab", Folder: "notebooks:/home/jovyan/work",
		// Disk: on Python's image with uv since part 6n (CI run 47501724352)
		KeepID: "1000:100", Memory: 1536, Disk: 4580,
		Secrets: []Secret{{Name: "token", Named: "the token for Jupyter"}},
		// ml: Python with TensorFlow and the MNIST data, for a first neural
		// network, without Julia and Ipopt (part 6m;
		// images/jupyter-tensorflow-mnist).
		// CI run 47497641160: 3.4 GB on the disk; at most 1.22 GB in memory
		// while MNIST trained three epochs, so 2 GB leave room for a second
		// notebook
		Variants: map[string]Variant{"ml": {About: "Python with TensorFlow and MNIST, without Julia and Ipopt",
			Memory: 2048, Disk: 3400}}},
	// the mailbox of the mail assistant (part 6g; mail.go): no port, no web
	// page, kp mailbox; its volume holds the account, which no backup takes:
	// the mailbox at the provider is the source. Its roles in PostgreSQL
	// are kingo 1.x's, which the workshop's workflows and flows use.
	{Name: "mail", Label: "Mail", Data: "/data", Memory: 256, Disk: 96, Stop: 60,
		CourseFolder: "mail-case:/opt/case", Classroom: []string{"sync_state"},
		Secrets: []Secret{
			{Name: "container", Named: "the mail service's password for PostgreSQL"},
			{Name: "n8n", Named: "n8n's password for the mail tables"},
			{Name: "agent", Named: "Langflow's password for the mail tables (n8n_workshop_mail_agent)"},
			{Name: "reply", Named: "Langflow's password for replies (n8n_workshop_mail_reply)"},
		}},
	// charts and dashboards on the course's data (part 7b; metabase.go):
	// its own database holds the questions, dashboards and its users;
	// classroom it reads and writes as the role student, as CloudBeaver.
	// Memory: -Xmx1g and what the JVM takes beside it, as its own memory
	// (memory.stat anon), not the files it read: 1.25 to 1.28 GB once warm
	// (CI run 47545168756). Disk: 1.09 GB (CI run 47538822268).
	{Name: "metabase", Label: "Metabase", Port: 3000, Health: "/api/health", DB: true, Memory: 1536, Disk: 1090,
		Anew: "an empty Metabase: your questions and dashboards go", Holds: "questions, dashboards and collections",
		// its log of each query (in monthly parts: query_execution_2027_01)
		// and how long each took, of its own tasks (sync, scans), of what
		// the student opened, and the notes of its search index, which it
		// builds again without them
		Logs: []string{"query_execution*", "query", "task_history", "audit_log*", "view_log*", "login_history", "recent_views",
			"search_index_metadata"},
		// what Metabase 0.64 writes by itself (CI runs 47538822268,
		// 47540007407): the browser's logins and when one was last, its
		// scheduler and its locks, the notes of its own start, how often
		// and when a question, a dashboard or a table was opened, and what
		// a question's last run gave (CI run 47545168756); those columns
		// and rows only, so that a change the student makes still counts
		Noise: []string{"core_session", "qrtz_*", "metabase_cluster_lock", "databasechangelog_version",
			"auth_identity.last_used_at", "auth_identity.updated_at", "core_user.last_login", "core_user.updated_at",
			"setting.key=startup-time-millis", "setting.key=settings-last-updated",
			"report_card.last_used_at", "report_card.view_count", "report_card.result_metadata",
			"report_dashboard.last_viewed_at", "report_dashboard.view_count",
			"metabase_table.view_count"},
		// its search index: a table with a new name at each rebuild, which
		// pg_dump may find dropped while it dumps; Metabase builds it again
		Skip: []string{"search_index__*"}},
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

// All are the names of every app kingo can run, in the order of the table.
func All() []string {
	out := make([]string, len(table))
	for i, a := range table {
		out[i] = a.Name
	}
	return out
}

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
	for i, a := range table {
		if a.With == "" {
			continue
		}
		if j := slices.IndexFunc(table, func(b App) bool { return b.Name == a.With }); j < 0 || j > i {
			panic(fmt.Sprintf("apps: %s comes along with %s, which must come before it in the table", a.Name, a.With))
		}
	}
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
			app, variant, _ := strings.Cut(name, ":")
			a, ok := Lookup(app)
			if _, known := a.Variants[variant]; !ok || variant != "" && !known {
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
		if _, ok := sets[from][a.Name]; ok && a.Name != "postgres" && a.With == "" {
			out = append(out, a.Name)
		}
	}
	return out
}

// KeyApps are the apps that may get the project's keys for models, of all
// a set from may have; from "": of all kingo can run.
func KeyApps(from string) []string {
	var out []string
	for _, a := range table {
		if _, ok := sets[from][a.Name]; a.Keys && (ok || from == "") {
			out = append(out, a.Name)
		}
	}
	return out
}

// HasSet reports whether this kingo knows the set from.
func HasSet(from string) bool { _, ok := sets[from]; return ok }

// VariantsOf are the variants of the app that the set from has, sorted.
func VariantsOf(from, app string) []string {
	var out []string
	for name := range sets[from] {
		if a, v, ok := strings.Cut(name, ":"); ok && a == app {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

// Course is what kingo needs of a course to run its apps.
type Course struct {
	Name   string   // as kingo keeps it: "abp-fmba-2027", or "abp-fmba-2027-preview"
	Offset int      // port-offset
	On     []string // the chosen apps, without PostgreSQL
	From   string   // the set of versions
	// Variants are the variants the course chose, by app: "jupyter": "ml"
	// (App.Variants).
	Variants map[string]string
	Dir      string // the course's project: files-for-apps/ is in it
	Keys     []Key  // the project's keys for the apps
	// Data is the course's course-data/, as kingo keeps the course: its
	// tables for classroom. "" for none.
	Data string
	// Templates is the course's app-templates/, its workflows and flows
	// for the apps; Version the course's version, which a template's copy
	// beside the student's names. "" for none.
	Templates, Version string
	// Source is the course's folder, as kingo-pod keeps the course: its
	// folders the apps read are in it (App.CourseFolder). "" for none.
	Source string
}

// Key is a key of the project that apps get: in n8n a credential, in
// Langflow a global variable, each named by its kind (Skizze, "Keys für
// Langflow und n8n").
type Key struct {
	Kind string // "openrouter", "anthropic"
	// Sum stands for the key in kingo-pod's sums of the apps (keys.Key.
	// Stamp): it changes with the key, and not when Touch ID turns on or
	// off. Open gives the key itself, only inside the request that puts
	// it into an app: with Touch ID, it may ask (part 7d).
	Sum  string
	Open func(ctx context.Context) (string, error)
	Apps []string // which apps get it: "n8n", "langflow"
}

// shown is what stands for the key where an app gets it, until the
// request: "key:<Sum>".
func (k Key) shown() string { return "key:" + k.Sum }

// keyError: the key did not open (Touch ID cancelled). That app goes
// without it this time, and kp up asks again.
type keyError struct {
	kind string
	err  error
}

func (e *keyError) Error() string { return e.err.Error() }
func (e *keyError) Unwrap() error { return e.err }

// open is the key itself.
func (k Key) open(ctx context.Context) (string, error) {
	v, err := k.Open(ctx)
	if err != nil {
		return "", &keyError{k.Kind, err}
	}
	return v, nil
}

// skipKey says a key that did not open because the student cancelled
// Touch ID or the Mac could not ask, and reports whether err was such:
// the loop of the app goes on with its other things, kp up ends well,
// and the next kp up asks again (kp asks once per run: keys.Opener). Ctrl-C
// stops at once; a lasting error (another Mac, no plugin) fails kp up.
func (m *Manager) skipKey(ctx context.Context, app string, err error) bool {
	var ke *keyError
	if !errors.As(err, &ke) || ctx.Err() != nil || !errors.Is(err, keys.ErrCancelled) && !errors.Is(err, keys.ErrLocked) {
		return false
	}
	m.say("! %s did not get your %s key, because %v. kp up asks again.", app, ke.kind, ke.err)
	return true
}

// Apps are PostgreSQL, the chosen apps and the sidecars that come along
// with them in the course's set, in the order they start.
func (c Course) Apps() []App {
	var out []App
	for _, a := range table {
		_, inSet := sets[c.From][a.Name]
		switch {
		case a.Name == "postgres", a.With == "" && slices.Contains(c.On, a.Name):
		case a.With != "" && inSet && slices.ContainsFunc(out, func(b App) bool { return b.Name == a.With }):
		default:
			continue
		}
		if v, ok := a.Variants[c.Variants[a.Name]]; ok {
			a.Memory, a.Disk = v.Memory, v.Disk
		}
		out = append(out, a)
	}
	return out
}

// Runs reports whether the app called name is among the course's apps.
func (c Course) Runs(name string) bool {
	return slices.ContainsFunc(c.Apps(), func(a App) bool { return a.Name == name })
}

// LocalURL is where the app a answers on this laptop:
// "http://127.0.0.1:7706".
func (c Course) LocalURL(a App) string {
	return fmt.Sprintf("http://127.0.0.1:%d", c.HostPort(a))
}

// NetworkHost is the app's name in the course's network: "langflow", the
// same in a course and in its preview. Each container's /etc/hosts holds
// it for every app beside the container's name (runArgs, part 7a).
func NetworkHost(app string) string { return app }

// NetworkURL is where the app a answers in the course's network, for the
// apps: "http://qdrant:6333".
func NetworkURL(a App) string {
	return fmt.Sprintf("http://%s:%d", NetworkHost(a.Name), a.Port)
}

// networkNames are both names of app in the course's network: its own and
// its container's, which workflows made before part 7a use.
func (c Course) networkNames(app string) []string {
	return []string{NetworkHost(app), c.Container(app)}
}

// Image is the image of app in the course's set: of its variant, if the
// course chose one.
func (c Course) Image(app string) (Image, error) {
	set, ok := sets[c.From]
	if !ok {
		return Image{}, fmt.Errorf("the course %s needs the app versions of kingo-pod %s, and this kingo-pod does not know them. Get a newer kingo-pod with: kp update", c.Name, c.From)
	}
	if v := c.Variants[app]; v != "" {
		img, ok := set[app+":"+v]
		if !ok { // the course was checked by another kingo-pod (code review of 6m)
			return Image{}, fmt.Errorf("the course %s chooses the variant %s of %s, and this kingo-pod does not know it. Get a newer kingo-pod with: kp update", c.Name, v, app)
		}
		return img, nil
	}
	return set[app], nil
}

// Container is the name of the container of app: "kingo-abp-fmba-2027-n8n".
// A course's preview gets its own containers and data this way.
func (c Course) Container(app string) string { return "kingo-pod-" + c.Name + "-" + app }

// Volume is the name of app's data: the same as its container's.
func (c Course) Volume(app string) string { return c.Container(app) }

// Network is the course's own network, in which the apps find one another
// by their names (NetworkHost) and their containers'.
func (c Course) Network() string { return "kingo-pod-" + c.Name }

// HostPort is where app answers on the laptop: its standard port plus the
// course's offset, so that two courses do not take the same ports (Skizze,
// "Ports").
// 0 for an app that publishes nothing.
func (c Course) HostPort(a App) int {
	if a.Port == 0 {
		return 0
	}
	return a.Port + c.Offset
}

// Ports are the ports on the laptop of every app kingo can run, for a
// course with offset.
func Ports(offset int) []int {
	var out []int
	for _, a := range table {
		if a.Port > 0 {
			out = append(out, a.Port+offset)
		}
	}
	return out
}

// CourseFolders are the folders of a course that its apps read
// (App.CourseFolder): "mail-case".
func CourseFolders() []string {
	var out []string
	for _, a := range table {
		if name, _, ok := strings.Cut(a.CourseFolder, ":"); ok {
			out = append(out, name)
		}
	}
	return out
}

// DiskNeed is what the images of the course's apps names take on the
// disk, in bytes, with the variants the course chose.
func (c Course) DiskNeed(names []string) int64 {
	var mb int64
	for _, a := range c.Apps() {
		if slices.Contains(names, a.Name) {
			mb += int64(a.Disk)
		}
	}
	return mb << 20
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
