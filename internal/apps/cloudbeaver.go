package apps

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
)

// CloudBeaverUser is the login kingo-pod gives CloudBeaver; its password is
// a secret of the app.
const CloudBeaverUser = "student"

// CloudBeaver, the course's SQL workbench in the browser (plan of step 6,
// part 6e): set up without clicks by its CB_* variables, no guests without
// a login, and the connection classroom as the role student, with its
// password saved, so that the student never types it (in kingo 1.x each
// student did once).
func init() {
	appHooks["cloudbeaver"] = hooks{
		env: func(r runCtx) map[string]string {
			return map[string]string{
				// the image sets no cap: the JVM took 1.5 GB of a 6 GB
				// machine for ~75 MB of heap in class (kingo 1.x, compose.yml)
				"JAVA_OPTS":      "-Xmx512m",
				"CB_SERVER_NAME": "kingo-pod " + r.c.Name,
				"CB_SERVER_URL":  fmt.Sprintf("http://localhost:%d", r.c.HostPort(r.a)),
				// the first start only, while the workspace is empty
				"CB_ADMIN_NAME":     CloudBeaverUser,
				"CB_ADMIN_PASSWORD": r.sec.Get("cloudbeaver", "password"),
				// CloudBeaver 26.3 lets guests in by itself (cloudbeaver-base.conf)
				"CLOUDBEAVER_APP_ANONYMOUS_ACCESS_ENABLED": "false",
			}
		},
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			err := m.setUpCloudBeaver(ctx, c, sec, save)
			if errors.Is(err, ErrCloudBeaverLogin) {
				// the other apps work: kp up says so and goes on; the new
				// login waits for the student's yes, as saved queries go
				m.say("! %s.", err)
				return nil
			}
			return err
		},
		login: func(sec Secrets) [][2]string {
			if pw := sec.Get("cloudbeaver", "password"); pw != "" {
				return [][2]string{{"User", CloudBeaverUser}, {"Password", pw}}
			}
			return nil
		},
		// CloudBeaver keeps its password in its workspace and takes CB_* only
		// while that is empty: a new login is a new workspace (plan of step 6)
		reset: &reset{ask: "Give CloudBeaver a new password?",
			say: "CloudBeaver starts with a new workspace: your saved queries and settings in it go. The data in classroom stays.",
			do:  resetCloudBeaver},
	}
}

// resetCloudBeaver makes CloudBeaver anew, with a new password: its
// container and its workspace go, then kp up makes and sets them up.
func resetCloudBeaver(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
	name := c.Container("cloudbeaver")
	if _, err := output(ctx, m.Podman, nil, "rm", "-f", "-t", "10", name); err != nil {
		return err
	}
	if _, err := output(ctx, m.Podman, nil, "volume", "rm", "-f", name); err != nil {
		return err
	}
	sec.App["cloudbeaver"]["password"] = n8nPassword()
	sec.forget("cloudbeaver")
	if err := save(); err != nil {
		return err
	}
	return m.Up(ctx, c)
}

// cloudBeaverProject is CloudBeaver's project whose connections each of
// its users sees.
const cloudBeaverProject = "g_GlobalConfiguration"

// ErrCloudBeaverLogin is CloudBeaver refusing kingo-pod's login: its
// workspace holds another password, as after a lost secrets file.
var ErrCloudBeaverLogin = errors.New("CloudBeaver does not take the password kingo-pod has for it. To give it a new one, run kp apps, pick CloudBeaver, then Reset the login")

// setUpCloudBeaver logs in to CloudBeaver and puts the connection
// classroom in: anew if it is missing, changed in place if kingo's part of
// it changed (the student's password after a lost secrets file).
func (m *Manager) setUpCloudBeaver(ctx context.Context, c Course, sec *Secrets, save func() error) error {
	gql, err := m.cloudBeaverLogin(ctx, c, *sec)
	if err != nil {
		return err
	}
	var have struct {
		UserConnections []struct{ ID, Name string } `json:"userConnections"`
	}
	if err := gql.query(ctx, `query($p: ID) { userConnections(projectId: $p) { id name } }`, map[string]any{"p": cloudBeaverProject}, &have); err != nil {
		return err
	}
	i := slices.IndexFunc(have.UserConnections, func(x struct{ ID, Name string }) bool { return x.Name == "classroom" })
	want := map[string]any{
		"name": "classroom", "driverId": "postgresql:postgres-jdbc",
		"host": c.Container("postgres"), "port": "5432", "databaseName": "classroom",
		"authModelId": "native", "credentials": map[string]string{"userName": "student", "userPassword": sec.Postgres.Student},
		"saveCredentials": true, "sharedCredentials": true,
	}
	vars := func(id string) map[string]any {
		config := maps.Clone(want)
		if id != "" {
			config["connectionId"] = id
		}
		return map[string]any{"c": config, "p": cloudBeaverProject}
	}
	return sec.put(slot("cloudbeaver", "classroom"), sumOf(want), i >= 0,
		func() error {
			return gql.query(ctx, `mutation($c: ConnectionConfig!, $p: ID) { createConnection(config: $c, projectId: $p) { id } }`, vars(""), nil)
		},
		func() error {
			return gql.query(ctx, `mutation($c: ConnectionConfig!, $p: ID) { updateConnection(config: $c, projectId: $p) { id } }`, vars(have.UserConnections[i].ID), nil)
		},
		save)
}

// cloudBeaverGQL is CloudBeaver's GraphQL API, logged in.
type cloudBeaverGQL struct{ api api }

// cloudBeaverLogin logs in to CloudBeaver as kingo-pod's user. Its web
// page sends the password as MD5 in capitals, as each property its login
// marks encryption="hash" (AuthProviderService.ts); the server hashes that
// once more.
func (m *Manager) cloudBeaverLogin(ctx context.Context, c Course, sec Secrets) (cloudBeaverGQL, error) {
	jar, _ := cookiejar.New(nil)
	gql := cloudBeaverGQL{api: m.appAPI(c, "cloudbeaver", nil)}
	gql.api.client = &http.Client{Transport: m.HTTP.Transport, Jar: jar}
	sum := md5.Sum([]byte(sec.Get("cloudbeaver", "password")))
	creds := map[string]string{"user": CloudBeaverUser, "password": strings.ToUpper(hex.EncodeToString(sum[:]))}
	var out struct {
		AuthLogin struct {
			AuthStatus string `json:"authStatus"`
		} `json:"authLogin"`
	}
	// a query in CloudBeaver's schema, not a mutation (service.auth.graphqls)
	err := gql.query(ctx, `query($c: Object) { authLogin(provider: "local", credentials: $c) { authStatus } }`, map[string]any{"c": creds}, &out)
	var refused *gqlError
	switch {
	case errors.As(err, &refused) && strings.Contains(refused.said, "Invalid user name or password"):
		return gql, ErrCloudBeaverLogin
	case err != nil:
		return gql, err
	case out.AuthLogin.AuthStatus != "SUCCESS":
		return gql, fmt.Errorf("CloudBeaver's login said %q", out.AuthLogin.AuthStatus)
	}
	return gql, nil
}

// gqlError is an answer of CloudBeaver's GraphQL API with errors.
type gqlError struct{ said string }

func (e *gqlError) Error() string { return "CloudBeaver said: " + e.said }

// query sends a query with its variables and reads data into out (nil:
// skipped).
func (g cloudBeaverGQL) query(ctx context.Context, query string, vars map[string]any, out any) error {
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := g.api.do(ctx, "POST", "/api/gql", map[string]any{"query": query, "variables": vars}, &answer); err != nil {
		return err
	}
	if len(answer.Errors) > 0 {
		var said []string
		for _, e := range answer.Errors {
			said = append(said, e.Message)
		}
		return &gqlError{said: strings.Join(said, "; ")}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer.Data, out)
}
