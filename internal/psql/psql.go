// Package psql is kingo-pod's small psql (part 7k). The agents run SQL in
// the course's PostgreSQL with psql (AGENTS.md, the skill use-the-apps), as
// the role agent from the PG* variables, and a fresh laptop has none: kp
// is it when it runs under the name psql (cmd/kp; the agents' tools
// folder links bin/psql to kp, internal/tools).
//
// It speaks what agents use of psql: SQL from -c, -f or a pipe, the flags
// that shape the output (-t, -A, -F, --csv, -x, -q), -v ON_ERROR_STOP=1,
// -1, psql's output and exit codes, and of the backslash commands those
// that look around (\d, \dt, \dn, \l and a few more, meta.go). Anything else
// it refuses with one line that says so, never silently.
package psql

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/frankhuettner/kingo-pod/v2/internal/version"
)

// psql's exit codes: a command failed (-c), the connection, a script that
// stopped at an error (ON_ERROR_STOP)
const (
	exitFail   = 1
	exitConn   = 2
	exitScript = 3
)

// Knows is what it does, for --version, --help and AGENTS.md.
const Knows = `SQL from -c, -f or a pipe, and the backslash commands \d, \dt, \dv, \dm, \di, \ds, \dn, \l, \x, \t, \a, \pset, \echo, \set ON_ERROR_STOP, \conninfo and \q`

// source is one -c or -f, in the order given.
type source struct {
	text string // the command of -c, or the file of -f
	file bool
}

type sources []source

func (s *sources) add(text string, file bool) { *s = append(*s, source{text, file}) }

// a pflag value that adds to the shared list, so -c and -f keep their order
type sourceFlag struct {
	list *sources
	file bool
}

func (f sourceFlag) String() string { return "" }
func (f sourceFlag) Type() string   { return "string" }
func (f sourceFlag) Set(v string) error {
	f.list.add(v, f.file)
	return nil
}

// options are what the flags say.
type options struct {
	sources                       sources
	host, port, user, db          string
	tuplesOnly, unaligned, csv    bool
	expanded, quiet, single, stop bool
	sep                           string
	footer                        bool
	list                          bool // -l: \l
}

// Main is psql with args (without the program's name); it returns the
// exit code.
func Main(args []string, in io.Reader, out, errw io.Writer) int {
	o, code, done := parse(args, out, errw)
	if done {
		return code
	}
	if len(o.sources) == 0 && !o.list {
		if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			fmt.Fprintln(errw, "psql: kingo-pod's small psql takes SQL from -c, -f or a pipe, not typed in a terminal: psql -c 'SELECT 1'")
			return exitFail
		}
	}
	ctx := context.Background()
	c, err := dial(ctx, o, errw)
	if err != nil {
		fmt.Fprintln(errw, connError(err))
		return exitConn
	}
	defer c.close()
	s := &session{o: o, c: c, out: out, errw: errw}
	return s.run(ctx, in)
}

// parse reads the flags; done means Main returns code at once (--version,
// --help, a wrong flag).
func parse(args []string, out, errw io.Writer) (o options, code int, done bool) {
	fs := pflag.NewFlagSet("psql", pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SortFlags = false
	fs.VarP(sourceFlag{&o.sources, false}, "command", "c", "run one command (SQL or one backslash command)")
	fs.VarP(sourceFlag{&o.sources, true}, "file", "f", "run the commands of a file (- is the input)")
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
	pset := fs.StringArrayP("pset", "P", nil, "only pager, footer, format, tuples_only")
	fs.BoolP("no-psqlrc", "X", false, "(it reads no psqlrc anyway)")
	fs.BoolP("no-password", "w", false, "(it never asks for a password)")
	ask := fs.BoolP("password", "W", false, "")
	fs.MarkHidden("password")
	ver := fs.BoolP("version", "V", false, "say what this is")
	help := fs.Bool("help", false, "this help")
	o.footer = true

	fail := func(format string, a ...any) (options, int, bool) {
		fmt.Fprintf(errw, "psql: error: "+format+"\n", a...)
		fmt.Fprintln(errw, "psql: kingo-pod's small psql knows "+Knows+"; psql --help lists its flags.")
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
		fmt.Fprintf(out, "psql is kingo-pod's small psql here: %s.\n\nUsage:\n  psql [OPTION]... [DBNAME [USERNAME]]\n\n%s", Knows, fs.FlagUsages())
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
		if name != "ON_ERROR_STOP" {
			return fail("-v %s: it knows only -v ON_ERROR_STOP=1", v)
		}
		on, ok := onOff(value)
		if !ok {
			return fail("-v %s: on or off", v)
		}
		o.stop = on
	}
	for _, p := range *pset {
		if err := o.pset(p); err != nil {
			return fail("-P %s: %v", p, err)
		}
	}
	return o, 0, false
}

// pset is one -P name=value.
func (o *options) pset(p string) error {
	name, value, _ := strings.Cut(p, "=")
	switch name {
	case "pager": // it never pages
	case "footer":
		on, ok := onOff(value)
		if !ok {
			return errors.New("on or off")
		}
		o.footer = on
	case "tuples_only":
		on, ok := onOff(value)
		if !ok {
			return errors.New("on or off")
		}
		o.tuplesOnly = on
	case "format":
		switch value {
		case "aligned":
			o.unaligned, o.csv = false, false
		case "unaligned":
			o.unaligned, o.csv = true, false
		case "csv":
			o.csv = true
		default:
			return errors.New("the formats are aligned, unaligned and csv")
		}
	default:
		return errors.New("it knows only pager, footer, format and tuples_only")
	}
	return nil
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
