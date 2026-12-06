package psql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// fake is a server that answers by the first rule whose text the query
// holds, and keeps the queries it got.
type fake struct {
	rules []rule
	seen  []string
	gone  bool
}

type rule struct {
	when string
	then []result
}

func (f *fake) exec(_ context.Context, sql string) []result {
	f.seen = append(f.seen, sql)
	for _, r := range f.rules {
		if strings.Contains(sql, r.when) {
			return r.then
		}
	}
	return []result{{tag: "SET"}}
}
func (f *fake) lost() bool     { return f.gone }
func (f *fake) info() connInfo { return connInfo{"classroom", "agent", "127.0.0.1", "7460"} }
func (f *fake) close()         {}

func str(s string) *string { return &s }

// two rows of a number and a text, the second text NULL
var ab = result{query: true, cols: []column{{name: "a", right: true}, {name: "b"}},
	rows: [][]*string{{str("1"), str("x")}, {str("10"), nil}}, tag: "SELECT 2"}

// run is psql with args and stdin against f; it returns the exit code,
// the output and the errors.
func run(t *testing.T, f *fake, stdin string, args ...string) (int, string, string) {
	t.Helper()
	was := dial
	dial = func(context.Context, options, io.Writer) (conn, error) { return f, nil }
	t.Cleanup(func() { dial = was })
	var out, errw strings.Builder
	code := Main(args, strings.NewReader(stdin), &out, &errw)
	return code, out.String(), errw.String()
}

func TestFormats(t *testing.T) {
	multi := result{query: true, cols: []column{{name: "t"}}, rows: [][]*string{{str("a\nbb")}}}
	two := result{query: true, cols: []column{{name: "k"}, {name: "v"}}, rows: [][]*string{{str("a\nb"), str("x")}}}
	empty := result{query: true, cols: []column{{name: "a"}}}
	wide := result{query: true, cols: []column{{name: "name"}}, rows: [][]*string{{str("김밥")}}}
	for _, c := range []struct {
		what string
		r    result
		args []string
		want string
	}{
		{"aligned, a number on the right, NULL empty", ab, nil, " a  | b \n----+---\n  1 | x\n 10 | \n(2 rows)\n\n"},
		{"a value over two lines", multi, nil, " t  \n----\n a +\n bb\n(1 row)\n\n"},
		{"a value over two lines, not in the last column", two, nil, " k | v \n---+---\n a+| x\n b | \n(1 row)\n\n"},
		{"no rows", empty, nil, " a \n---\n(0 rows)\n\n"},
		{"wide letters", wide, nil, " name \n------\n 김밥\n(1 row)\n\n"},
		{"-t", ab, []string{"-t"}, "  1 | x\n 10 | \n\n"},
		{"-A", ab, []string{"-A"}, "a|b\n1|x\n10|\n(2 rows)\n"},
		{"-tA, as agents count", ab, []string{"-tA"}, "1|x\n10|\n"},
		{"-A -F", ab, []string{"-A", "-F", ";"}, "a;b\n1;x\n10;\n(2 rows)\n"},
		{"-P footer=off", ab, []string{"-P", "footer=off"}, " a  | b \n----+---\n  1 | x\n 10 | \n\n"},
		{"--csv", ab, []string{"--csv"}, "a,b\n1,x\n10,\n"},
		{"--csv with -t", ab, []string{"--csv", "-t"}, "1,x\n10,\n"},
		{"-x", ab, []string{"-x"}, "-[ RECORD 1 ]\na | 1\nb | x\n-[ RECORD 2 ]\na | 10\nb | \n\n"},
		// psql: the values' column as wide as the record line, "+" in a column of its own
		{"-x, a value over two lines", multi, []string{"-x"}, "-[ RECORD 1 ]\nt | a       +\n  | bb\n\n"},
		{"-x -t: rules between the records", ab, []string{"-x", "-t"}, "a | 1\nb | x\n--+---\na | 10\nb | \n\n"},
		{"-x without rows", empty, []string{"-x"}, "(0 rows)\n\n"},
		{"-x -A", ab, []string{"-x", "-A"}, "a|1\nb|x\n\na|10\nb|\n"},
	} {
		f := &fake{rules: []rule{{"SELECT", []result{c.r}}}}
		code, out, errw := run(t, f, "", append(c.args, "-c", "SELECT")...)
		if code != 0 || out != c.want || errw != "" {
			t.Errorf("%s: %d\n%q\nwant\n%q\n%s", c.what, code, out, c.want, errw)
		}
	}
	// a field with the separator, a quote or a line break goes in quotes
	odd := result{query: true, cols: []column{{name: "a,b"}}, rows: [][]*string{{str(`say "hi"`)}, {str("1\n2")}, {str("")}}}
	f := &fake{rules: []rule{{"SELECT", []result{odd}}}}
	if _, out, _ := run(t, f, "", "--csv", "-c", "SELECT"); out != "\"a,b\"\n\"say \"\"hi\"\"\"\n\"1\n2\"\n\n" {
		t.Errorf("csv: %q", out)
	}
}

func TestRecordLineIsAsWideAsTheRecord(t *testing.T) {
	long := result{query: true, cols: []column{{name: "a_rather_long_name"}}, rows: [][]*string{{str("a value that is long")}}}
	f := &fake{rules: []rule{{"SELECT", []result{long}}}}
	_, out, _ := run(t, f, "", "-x", "-c", "SELECT")
	first, _, _ := strings.Cut(out, "\n")
	// psql: "-[ RECORD 1 ]" with rules to the name's width, "+", and to the value's
	if want := "-[ RECORD 1 ]------+---------------------"; first != want {
		t.Errorf("%q\nwant %q", first, want)
	}
}

func TestCommandTags(t *testing.T) {
	f := &fake{rules: []rule{{"CREATE", []result{{tag: "CREATE TABLE"}, {tag: "INSERT 0 1"}}}}}
	if _, out, _ := run(t, f, "", "-c", "CREATE TABLE t (x int); INSERT INTO t VALUES (1)"); out != "CREATE TABLE\nINSERT 0 1\n" {
		t.Errorf("tags: %q", out)
	}
	if _, out, _ := run(t, f, "", "-q", "-c", "CREATE TABLE t (x int)"); out != "" {
		t.Errorf("-q: %q", out)
	}
	// -c sends its text as one query, as psql does
	if len(f.seen) != 2 || f.seen[0] != "CREATE TABLE t (x int); INSERT INTO t VALUES (1)" {
		t.Errorf("sent: %q", f.seen)
	}
}

var missing = &pgconn.PgError{Severity: "ERROR", Code: "42P01", Message: `relation "nope" does not exist`, Position: 15}

func TestErrorsAndExitCodes(t *testing.T) {
	f := &fake{rules: []rule{{"nope", []result{{err: missing}}}, {"SELECT", []result{ab}}}}
	code, _, errw := run(t, f, "", "-c", "SELECT * FROM nope")
	want := "ERROR:  relation \"nope\" does not exist\nLINE 1: SELECT * FROM nope\n                      ^\n"
	if code != 1 || errw != want {
		t.Errorf("-c: %d %q", code, errw)
	}
	// psql's code is the last one's
	if code, _, _ := run(t, f, "", "-c", "SELECT * FROM nope", "-c", "SELECT 1"); code != 0 {
		t.Errorf("then a good one: %d", code)
	}
	f.seen = nil
	if code, _, _ := run(t, f, "", "-v", "ON_ERROR_STOP=1", "-c", "SELECT * FROM nope", "-c", "SELECT 1"); code != 1 || len(f.seen) != 1 {
		t.Errorf("-c with ON_ERROR_STOP: %d, sent %q", code, f.seen)
	}

	script := "SELECT 1;\nSELECT *\nFROM nope;\nSELECT 2;\n"
	f.seen = nil
	code, out, errw := run(t, f, script)
	if code != 0 || len(f.seen) != 3 || !strings.HasPrefix(errw, "psql:<stdin>:2: ERROR:  relation") || strings.Count(out, "(2 rows)") != 2 {
		t.Errorf("a script goes on: %d %q %q %q", code, f.seen, out, errw)
	}
	f.seen = nil
	code, out, errw = run(t, f, script, "-v", "ON_ERROR_STOP=1")
	if code != 3 || len(f.seen) != 2 || strings.Count(out, "(2 rows)") != 1 {
		t.Errorf("a script stops: %d %q %q %q", code, f.seen, out, errw)
	}
	f.seen = nil
	if code, _, _ := run(t, f, `\set ON_ERROR_STOP on`+"\n"+script); code != 3 || len(f.seen) != 2 {
		t.Errorf(`\set ON_ERROR_STOP: %d %q`, code, f.seen)
	}
	// -1: one transaction, given up at the stop
	f.seen = nil
	if code, _, _ := run(t, f, script, "-1", "-v", "ON_ERROR_STOP=1"); code != 3 || f.seen[0] != "BEGIN" || f.seen[len(f.seen)-1] != "ROLLBACK" {
		t.Errorf("-1: %d %q", code, f.seen)
	}

	// the connection: psql's exit code 2
	was := dial
	t.Cleanup(func() { dial = was })
	dial = func(context.Context, options, io.Writer) (conn, error) {
		return nil, errors.New("dial tcp 127.0.0.1:7460: connect: connection refused")
	}
	var out2, errw2 strings.Builder
	if code := Main([]string{"-c", "SELECT 1"}, strings.NewReader(""), &out2, &errw2); code != 2 || !strings.HasPrefix(errw2.String(), "psql: error: ") {
		t.Errorf("no connection: %d %q", code, errw2.String())
	}
}

func TestFlags(t *testing.T) {
	f := &fake{}
	if code, out, _ := run(t, f, "", "--version"); code != 0 || !strings.HasPrefix(out, "psql (kingo-pod's small psql) ") {
		t.Errorf("--version: %d %q", code, out)
	}
	if code, out, _ := run(t, f, "", "--help"); code != 0 || !strings.Contains(out, `\dt`) || !strings.Contains(out, "--tuples-only") {
		t.Errorf("--help: %d %q", code, out)
	}
	for _, args := range [][]string{{"--nope"}, {"-v", "ECHO=all"}, {"-P", "border=2"}, {"-W"}, {"a", "b", "c"}} {
		if code, _, errw := run(t, f, "", args...); code != 1 || !strings.Contains(errw, "kingo-pod's small psql knows") {
			t.Errorf("%v: %d %q", args, code, errw)
		}
	}
	// what agents type: -X, -w, -P pager=off, dbname and user as arguments
	o, code, done := parse([]string{"-X", "-w", "-P", "pager=off", "-qAtc", "SELECT 1", "-f", "x.sql", "classroom", "agent"}, io.Discard, io.Discard)
	if done || code != 0 || o.db != "classroom" || o.user != "agent" || !o.quiet || !o.unaligned || !o.tuplesOnly ||
		len(o.sources) != 2 || o.sources[0] != (source{"SELECT 1", false}) || o.sources[1] != (source{"x.sql", true}) {
		t.Errorf("parse: %+v %d %v", o, code, done)
	}
}

func TestSplit(t *testing.T) {
	script := "SELECT 1;\n\\dt public.*\nSELECT 'a;b', E'it\\'s;';\n" +
		"CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;\n" +
		"/* a; /* nested; */ */ SELECT \"x;y\" FROM t;\n-- only a comment;\n  \\q\nSELECT 2"
	var got []string
	for _, s := range split(script) {
		got = append(got, fmtStatement(s))
	}
	want := []string{"1 SELECT 1;", `2 \dt public.*`, `3 SELECT 'a;b', E'it\'s;';`,
		"4 CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;",
		`5 /* a; /* nested; */ */ SELECT "x;y" FROM t;`, `7 \q`, "6 -- only a comment;\n  \nSELECT 2"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func fmtStatement(s statement) string { return fmt.Sprintf("%d %s", s.line, s.text) }

func TestPattern(t *testing.T) {
	for _, c := range []struct{ in, schema, name string }{
		{"", "", ""},
		{"sales", "", "^(sales)$"},
		{"Sales", "", "^(sales)$"},
		{`"Sales"`, "", "^(Sales)$"},
		{"public.*", "^(public)$", "^(.*)$"},
		{"public.", "^(public)$", ""},
		{"sal?s", "", "^(sal.s)$"},
		{"a.b.c", "^(b)$", "^(c)$"},
		{`"a.b"`, "", `^(a\.b)$`},
	} {
		if s, n := patternRegex(c.in); s != c.schema || n != c.name {
			t.Errorf("%q: %q %q", c.in, s, n)
		}
	}
}

func TestBackslashCommands(t *testing.T) {
	list := result{query: true, cols: []column{{name: "Schema"}, {name: "Name"}, {name: "Type"}, {name: "Owner"}},
		rows: [][]*string{{str("public"), str("sales"), str("table"), str("kingo")}}}
	f := &fake{rules: []rule{{"pg_class", []result{list}}}}
	code, out, _ := run(t, f, "", "-c", `\dt public.*`)
	want := "       List of relations\n Schema | Name  | Type  | Owner \n--------+-------+-------+-------\n public | sales | table | kingo\n(1 row)\n\n"
	if code != 0 || out != want {
		t.Errorf("\\dt: %d\n%q\nwant\n%q", code, out, want)
	}
	if q := f.seen[0]; !strings.Contains(q, "c.relkind IN ('r','p')") || !strings.Contains(q, `'^(public)$'`) || strings.Contains(q, "pg_table_is_visible") {
		t.Errorf("\\dt public.*: %s", q)
	}
	f.seen = nil
	run(t, f, "", "-c", `\dt+ sales`)
	if q := f.seen[0]; !strings.Contains(q, `'^(sales)$'`) || !strings.Contains(q, "pg_table_is_visible") {
		t.Errorf("\\dt+ sales: %s", q)
	}

	// \d: the columns, then the indexes in place of the row count
	rel := result{query: true, cols: []column{{name: "oid"}, {name: "nspname"}, {name: "relname"}, {name: "relkind"}},
		rows: [][]*string{{str("16390"), str("public"), str("orders"), str("r")}}}
	cols := result{query: true, cols: []column{{name: "Column"}, {name: "Type"}, {name: "Collation"}, {name: "Nullable"}, {name: "Default"}},
		rows: [][]*string{{str("id"), str("integer"), str(""), str("not null"), str("nextval('orders_id_seq'::regclass)")}}}
	idx := result{query: true, cols: make([]column, 5), rows: [][]*string{{str("orders_pkey"), str("t"), str("t"), str("CREATE UNIQUE INDEX orders_pkey ON public.orders USING btree (id)"), str("f")}}}
	none := result{query: true, cols: make([]column, 2)}
	f = &fake{rules: []rule{{"c.relkind\nFROM", []result{rel}}, {"pg_attribute", []result{cols}}, {"pg_index", []result{idx}}, {"pg_constraint", []result{none}}}}
	code, out, errw := run(t, f, "", "-c", `\d orders`)
	if code != 0 || !strings.Contains(out, `Table "public.orders"`) || !strings.Contains(out, " id     | integer |           | not null | nextval('orders_id_seq'::regclass)\nIndexes:\n    \"orders_pkey\" PRIMARY KEY, btree (id)\n\n") || strings.Contains(out, "row") {
		t.Errorf("\\d orders: %d\n%s\n%s", code, out, errw)
	}

	// nothing found: psql's line, no failure
	f = &fake{rules: []rule{{"pg_class", []result{{query: true, cols: list.cols}}}}}
	if code, _, errw := run(t, f, "", "-c", `\d nope`); code != 0 || errw != "Did not find any relation named \"nope\".\n" {
		t.Errorf("\\d nope: %d %q", code, errw)
	}

	// the others: what they say, and what is refused
	f = &fake{}
	if _, out, _ := run(t, f, `\conninfo`+"\n"+`\echo 'it''s done'`+"\n"+`\x`+"\n"); out != "You are connected to database \"classroom\" as user \"agent\" on host \"127.0.0.1\" at port \"7460\".\nit's done\nExpanded display is on.\n" {
		t.Errorf("\\conninfo, \\echo, \\x: %q", out)
	}
	code, _, errw = run(t, f, "", "-c", `\gset`)
	if code != 1 || !strings.HasPrefix(errw, `kingo-pod's psql does not know \gset; use SQL.`) {
		t.Errorf("\\gset: %d %q", code, errw)
	}
	// \q ends a script
	f.seen = nil
	if code, _, _ := run(t, f, "SELECT 1;\n\\q\nSELECT 2;\n"); code != 0 || len(f.seen) != 1 {
		t.Errorf("\\q: %d %q", code, f.seen)
	}
}

func TestPlace(t *testing.T) {
	n, text, col, ok := place("SELECT 1;\nSELECT x FROM\n t", 18)
	if !ok || n != 2 || text != "SELECT x FROM" || col != 7 {
		t.Errorf("%d %q %d %v", n, text, col, ok)
	}
}
