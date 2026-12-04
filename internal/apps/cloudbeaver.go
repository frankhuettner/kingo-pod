package apps

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"strings"
)

// CloudBeaverUser is the login kingo-pod gives CloudBeaver; its password is
// a secret of the app.
const CloudBeaverUser = "student"

// CloudBeaver, the course's SQL workbench in the browser (plan of step 6,
// part 6e): set up without clicks by its CB_* variables, no guests without
// a login, and the connection classroom as the role student, with its
// password saved, so that the student never types it (in kingo 1.x each
// student did once). Both come into its workspace at its first start only:
// the CB_* variables, and conf/initial-data-sources.conf, which its start
// script copies there (run-cloudbeaver-server.sh). Its API could not save
// the password of a shared connection ("Session secret controller not
// found", CI run 47423569854).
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
		files: func(r runCtx) map[string]string {
			return map[string]string{"/opt/cloudbeaver/conf/initial-data-sources.conf": cloudBeaverSources(r.c, r.sec)}
		},
		// whether CloudBeaver still takes the password: its workspace holds
		// the one of its first start
		// once for each password: CloudBeaver refuses logins that come
		// often ("Too frequent authentication requests", CI run
		// 47425678451), and a login that worked keeps working
		setUp: func(ctx context.Context, m *Manager, c Course, sec *Secrets, save func() error) error {
			sum := sumOf(sec.Get("cloudbeaver", "password"))
			if sec.Sums[slot("cloudbeaver", "login")] == sum {
				return nil
			}
			_, err := m.cloudBeaverLogin(ctx, c, *sec)
			switch {
			case errors.Is(err, ErrCloudBeaverLogin):
				// the other apps work: kp up says so and goes on; the new
				// login waits for the student's yes, as saved queries go
				m.say("! %s.", err)
			case err != nil:
				m.say("! kingo-pod could not check the login of CloudBeaver: %v.", err)
			default:
				return sec.note(slot("cloudbeaver", "login"), sum, save)
			}
			return nil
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

// ErrCloudBeaverLogin is CloudBeaver refusing kingo-pod's login: its
// workspace holds another password, as after a lost secrets file.
var ErrCloudBeaverLogin = errors.New("CloudBeaver does not take the password kingo-pod has for it. To give it a new one, run kp apps, pick CloudBeaver, then Reset the login")

// cloudBeaverSources is the connection classroom for CloudBeaver's
// workspace, as the role student with its password, which CloudBeaver
// keeps then (DBeaver reads user and password of a connection's
// configuration; kingo 1.x: cloudbeaver/data-sources.json, without them).
func cloudBeaverSources(c Course, sec Secrets) string {
	pg := c.Container("postgres")
	data, _ := json.MarshalIndent(map[string]any{
		"folders": map[string]any{},
		"connections": map[string]any{"classroom": map[string]any{
			"provider": "postgresql", "driver": "postgres-jdbc", "name": "classroom", "save-password": true,
			"configuration": map[string]any{
				"host": pg, "port": "5432", "database": "classroom", "url": "jdbc:postgresql://" + pg + ":5432/classroom",
				"configurationType": "MANUAL", "type": "dev", "auth-model": "native",
				"user": "student", "password": sec.Postgres.Student,
			},
		}},
	}, "", "  ")
	return string(data) + "\n"
}

// cloudBeaverGQL is CloudBeaver's GraphQL API, logged in.
type cloudBeaverGQL struct{ api api }

// cloudBeaverLogin logs in to CloudBeaver as kingo-pod's user, on its
// GraphQL API. Its web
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
	// "User authentication failed: Invalid user credentials" (CloudBeaver
	// 26.3, CI run 47425678451); its local provider's own words
	case errors.As(err, &refused) && (strings.Contains(refused.said, "Invalid user credentials") || strings.Contains(refused.said, "Invalid user name or password")):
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
