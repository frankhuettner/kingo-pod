// Package psql is kingo-pod's small psql (part 7k). The agents run SQL in
// the course's PostgreSQL with psql (AGENTS.md, the skill use-the-apps), as
// the role agent from the PG* variables, and a fresh laptop has none: kp
// is it when it runs under the name psql (cmd/kp; the agents' tools
// folder links bin/psql to kp, internal/tools).
//
// It does what agents use of psql 16, as psql does it (its source:
// src/bin/psql, src/fe_utils): SQL from -c, -f or a pipe, COPY to and from
// the terminal's streams, the output and its flags (-t, -A, -F, --csv,
// -x, -q), -v ON_ERROR_STOP=1, -1, the exit codes, errors as libpq
// writes them, and of the backslash commands those that look around
// (meta.go). Commands that only shape the output it skips with a warning;
// anything else it refuses with one line that says what it knows.
package psql

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// psql's exit codes: a command failed (-c), the connection, a script that
// stopped at an error (ON_ERROR_STOP) or at Ctrl-C
const (
	exitFail   = 1
	exitConn   = 2
	exitScript = 3
)

// source is one -c or -f, in the order given.
type source struct {
	text string // the command of -c, or the file of -f
	file bool
}

// options are what the flags say.
type options struct {
	sources                    []source
	host, port, user, db       string
	tuplesOnly, unaligned, csv bool
	expanded, quiet, single    bool
	stop                       bool // ON_ERROR_STOP
	list                       bool // -l: \l
	sep                        string
}

// Main is psql with args (without the program's name); it returns the
// exit code. Ctrl-C and SIGTERM cancel the running query on the server.
func Main(args []string, in io.Reader, out, errw io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, args, in, out, errw)
}

func run(ctx context.Context, args []string, in io.Reader, out, errw io.Writer) int {
	o, code, done := parse(args, out, errw)
	if done {
		return code
	}
	terminal := false
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		terminal = true
		if len(o.sources) == 0 && !o.list {
			fmt.Fprintln(errw, "psql: kingo-pod's small psql takes SQL from -c, -f or a pipe, not typed in a terminal: psql -c 'SELECT 1'")
			return exitFail
		}
	}
	w := bufio.NewWriter(out)
	defer w.Flush()
	s := &session{o: o, out: w, errw: errw, in: in, terminal: terminal}
	c, err := dial(ctx, o, s.notice)
	if err != nil {
		fmt.Fprintln(errw, connError(err))
		return exitConn
	}
	defer c.close()
	s.c = c
	return s.run(ctx)
}

// parse reads the flags; done means Main returns code at once (--version,
// --help, a wrong flag).
func parse(args []string, out, errw io.Writer) (o options, code int, done bool) {
	fs := pflag.NewFlagSet("psql", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SortFlags = false
	add := func(file bool) func(string) error {
		return func(v string) error { o.sources = append(o.sources, source{v, file}); return nil }
	}
	fs.FuncP("command", "c", "run one command (SQL, or one backslash command)", add(false))
	fs.FuncP("file", "f", "run the commands of a file (- is the input)", add(true))
	fs.StringVarP(&o.host, "host", "h", "", "the server's host (else PGHOST)")
	fs.StringVarP(&o.port, "port", "p", "", "the server's port (else PGPORT)")
	fs.StringVarP(&o.user, "username", "U", "", "the user (else PGUSER)")
	fs.StringVarP(&o.db, "dbname", "d", "", "the database, or a connection string (else PGDATABASE)")
	fs.BoolVarP(&o.tuplesOnly, "tuples-only", "t", false, "rows only: no header, no footer")
	fs.BoolVarP(&o.unaligned, "no-align", "A", false, "unaligned output, fields split by -F")
	fs.StringVarP(&o.sep, "field-separator", "F", "|", "the field separator of -A")
	fs.BoolVar(&o.csv, "csv", false, "CSV output")
	fs.BoolVarP(&o.expanded, "expanded", "x", false, "one line per field")
	fs.BoolVarP(&o.quiet, "quiet", "q", false, "no command tags such as CREATE TABLE")
	fs.BoolVarP(&o.single, "single-transaction", "1", false, "run everything in one transaction")
	fs.BoolVarP(&o.list, "list", "l", false, "list the databases")
	vars := fs.StringArrayP("set", "v", nil, "only ON_ERROR_STOP=1")
	pset := fs.StringArrayP("pset", "P", nil, "(skipped: it only shapes the output)")
	fs.BoolP("no-psqlrc", "X", false, "(it reads no psqlrc anyway)")
	fs.BoolP("no-password", "w", false, "(it never asks for a password)")
	ask := fs.BoolP("password", "W", false, "")
	fs.MarkHidden("password")
	ver := fs.BoolP("version", "V", false, "say what this is")
	help := fs.Bool("help", false, "this help")

	fail := func(format string, a ...any) (options, int, bool) {
		fmt.Fprintf(errw, "psql: error: "+format+"\n", a...)
		fmt.Fprintln(errw, "psql: kingo-pod's small psql knows "+Knows()+"; psql --help lists its flags.")
		return o, exitFail, true
	}
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
	}
	switch {
	case *ver:
		fmt.Fprintf(out, "psql (kingo-pod's small psql) %s\n", version.Version)
		return o, 0, true
	case *help:
		fmt.Fprintf(out, "psql is kingo-pod's small psql here: %s.\n\nUsage:\n  psql [OPTION]... [DBNAME [USERNAME]]\n\n%s", Knows(), fs.FlagUsages())
		return o, 0, true
	case *ask:
		return fail("it never asks for a password: it takes PGPASSWORD")
	}
	switch rest := fs.Args(); len(rest) {
	case 2:
		o.user = cmp.Or(o.user, rest[1])
		fallthrough
	case 1:
		o.db = cmp.Or(o.db, rest[0])
	case 0:
	default:
		return fail("too many arguments: %s", strings.Join(rest[2:], " "))
	}
	for _, v := range *vars {
		name, value, _ := strings.Cut(v, "=")
		on, ok := onOff(value)
		if name != "ON_ERROR_STOP" || !ok {
			return fail("-v %s: it knows only -v ON_ERROR_STOP=1 (or 0)", v)
		}
		o.stop = on
	}
	for _, p := range *pset {
		if !strings.HasPrefix(p, "pager") {
			fmt.Fprintf(errw, "psql: kingo-pod's small psql skips -P %s: it only shapes the output\n", p)
		}
	}
	return o, 0, false
}

// onOff reads a boolean as psql does.
func onOff(v string) (on, ok bool) {
	switch strings.ToLower(v) {
	case "", "1", "on", "true", "yes", "t", "y":
		return true, true
	case "0", "off", "false", "no", "f", "n":
		return false, true
	}
	return false, false
}
