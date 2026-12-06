package psql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// fake is a server that answers by the first rule whose text the query
// holds, and keeps the queries it got.
type fake struct {
	rules  []rule
	seen   []string
	gone   bool
	copied string           // what COPY … FROM STDIN read
	during func(sql string) // called for each query, before the answer
	notice func(*pgconn.PgError)
}

type rule struct {
	when string
	then []result
}

func (f *fake) exec(_ context.Context, sql string, each func(result)) {
	f.seen = append(f.seen, sql)
	if f.during != nil {
		f.during(sql)
	}
	for _, r := range f.rules {
		if strings.Contains(sql, r.when) {
			for _, res := range r.then {
				each(res)
			}
			return
		}
	}
	each(result{tag: "SET"})
}

func (f *fake) copyTo(_ context.Context, w io.Writer, sql string) (string, error) {
	f.seen = append(f.seen, sql)
	io.WriteString(w, "1\tx\n2\ty\n")
	return "COPY 2", nil
}

func (f *fake) copyFrom(_ context.Context, r io.Reader, sql string) (string, error) {
	f.seen = append(f.seen, sql)
	data, _ := io.ReadAll(r)
	f.copied = string(data)
	return "COPY 2", nil
}

func (f *fake) lost() bool { return f.gone }
func (f *fake) close()     {}

func str(s string) *string { return &s }

// two rows of a number and a text, the second text NULL
var ab = result{query: true, cols: []column{{name: "a", right: true}, {name: "b"}},
	rows: [][]*string{{str("1"), str("x")}, {str("10"), nil}}, tag: "SELECT 2"}

// psqlRun is psql with args and stdin against f, in ctx; it returns the
// exit code, the output and the errors.
func psqlRun(t *testing.T, ctx context.Context, f *fake, stdin string, args ...string) (int, string, string) {
	t.Helper()
	was := dial
	dial = func(_ context.Context, _ options, notice func(*pgconn.PgError)) (conn, error) {
		f.notice = notice
		return f, nil
	}
	t.Cleanup(func() { dial = was })
	var out, errw strings.Builder
	code := run(ctx, args, strings.NewReader(stdin), &out, &errw)
	return code, out.String(), errw.String()
}

func psql(t *testing.T, f *fake, stdin string, args ...string) (int, string, string) {
	t.Helper()
	return psqlRun(t, context.Background(), f, stdin, args...)
}

func TestFormats(t *testing.T) {
	multi := result{query: true, cols: []column{{name: "t"}}, rows: [][]*string{{str("a\nbb")}}}
	two := result{query: true, cols: []column{{name: "k"}, {name: "v"}}, rows: [][]*string{{str("a\nb"), str("x")}}}
	empty := result{query: true, cols: []column{{name: "a"}}}
	wide := result{query: true, cols: []column{{name: "name"}}, rows: [][]*string{{str("김밥")}}}
	// a mail's body with CRLF, a tab and a bell: pg_wcsformat's \r, spaces and \x07
	crlf := result{query: true, cols: []column{{name: "body"}}, rows: [][]*string{{str("Hi\r\nyou\tthere\a")}}}
	returning := result{query: true, cols: []column{{name: "id", right: true}}, rows: [][]*string{{str("7")}}, tag: "INSERT 0 1"}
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
		{"control characters", crlf, nil, "       body        \n-------------------\n Hi\\r" + strings.Repeat(" ", 13) + "+\n you     there\\x07\n(1 row)\n\n"},
		{"INSERT … RETURNING: the table, then the tag", returning, nil, " id \n----\n  7\n(1 row)\n\nINSERT 0 1\n"},
		{"-q: no tag after RETURNING", returning, []string{"-q"}, " id \n----\n  7\n(1 row)\n\n"},
		{"-t", ab, []string{"-t"}, "  1 | x\n 10 | \n\n"},
		{"-A", ab, []string{"-A"}, "a|b\n1|x\n10|\n(2 rows)\n"},
		{"-A keeps control characters", crlf, []string{"-A"}, "body\nHi\r\nyou\tthere\a\n(1 row)\n"},
		{"-tA, as agents count", ab, []string{"-tA"}, "1|x\n10|\n"},
		{"-A -F", ab, []string{"-A", "-F", ";"}, "a;b\n1;x\n10;\n(2 rows)\n"},
		{"--csv", ab, []string{"--csv"}, "a,b\n1,x\n10,\n"},
		{"--csv with -t", ab, []string{"--csv", "-t"}, "1,x\n10,\n"},
		{"--csv -x", ab, []string{"--csv", "-x"}, "a,1\nb,x\na,10\nb,\n"},
		{"-x", ab, []string{"-x"}, "-[ RECORD 1 ]\na | 1\nb | x\n-[ RECORD 2 ]\na | 10\nb | \n\n"},
		// psql: the values' column as wide as the record line, "+" in a column of its own
		{"-x, a value over two lines", multi, []string{"-x"}, "-[ RECORD 1 ]\nt | a       +\n  | bb\n\n"},
		{"-x -t: rules between the records", ab, []string{"-x", "-t"}, "a | 1\nb | x\n--+---\na | 10\nb | \n\n"},
		{"-x without rows", empty, []string{"-x"}, "(0 rows)\n\n"},
		{"-x -A", ab, []string{"-x", "-A"}, "a|1\nb|x\n\na|10\nb|\n"},
	} {
		f := &fake{rules: []rule{{"SELECT", []result{c.r}}}}
		code, out, errw := psql(t, f, "", append(c.args, "-c", "SELECT")...)
		if code != 0 || out != c.want || errw != "" {
			t.Errorf("%s: %d\n%q\nwant\n%q\n%s", c.what, code, out, c.want, errw)
		}
	}
	// psql's csv_print_field: a comma, a quote, a line break, and \. in quotes
	odd := result{query: true, cols: []column{{name: "a,b"}}, rows: [][]*string{{str(`say "hi"`)}, {str("1\n2")}, {str(`\.`)}, {str("")}}}
	f := &fake{rules: []rule{{"SELECT", []result{odd}}}}
	if _, out, _ := psql(t, f, "", "--csv", "-c", "SELECT"); out != "\"a,b\"\n\"say \"\"hi\"\"\"\n\"1\n2\"\n\"\\.\"\n\n" {
		t.Errorf("csv: %q", out)
	}
}

func TestRecordLine(t *testing.T) {
	for _, c := range []struct {
		n, hw, dw int
		want      string
	}{
		{1, 1, 8, "-[ RECORD 1 ]"}, // the head is longer than the rule
		{1, 18, 20, "-[ RECORD 1 ]------+---------------------"},
		{1, 11, 3, "-[ RECORD 1 ]----"}, // the head ends inside "-+-"
		{0, 1, 2, "--+---"},             // -t: a plain rule
	} {
		if got := strings.TrimSuffix(recordLine(c.n, c.hw, c.dw), "\n"); got != c.want {
			t.Errorf("%d %d %d: %q, want %q", c.n, c.hw, c.dw, got, c.want)
		}
	}
}

func TestCommandTags(t *testing.T) {
	f := &fake{rules: []rule{{"CREATE", []result{{tag: "CREATE TABLE"}, {tag: "INSERT 0 1"}}}}}
	if _, out, _ := psql(t, f, "", "-c", "CREATE TABLE t (x int); INSERT INTO t VALUES (1)"); out != "CREATE TABLE\nINSERT 0 1\n" {
		t.Errorf("tags: %q", out)
	}
	if _, out, _ := psql(t, f, "", "-q", "-c", "CREATE TABLE t (x int)"); out != "" {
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
	code, _, errw := psql(t, f, "", "-c", "SELECT * FROM nope")
	if want := "ERROR:  relation \"nope\" does not exist\nLINE 1: SELECT * FROM nope\n                      ^\n"; code != 1 || errw != want {
		t.Errorf("-c: %d %q", code, errw)
	}
	// psql's code is the last one's
	if code, _, _ := psql(t, f, "", "-c", "SELECT * FROM nope", "-c", "SELECT 1"); code != 0 {
		t.Errorf("then a good one: %d", code)
	}
	f.seen = nil
	if code, _, _ := psql(t, f, "", "-v", "ON_ERROR_STOP=1", "-c", "SELECT * FROM nope", "-c", "SELECT 1"); code != 1 || len(f.seen) != 1 {
		t.Errorf("-c with ON_ERROR_STOP: %d, sent %q", code, f.seen)
	}

	// a script: psql names the line where the statement ends, and LINE
	// counts within the statement
	script := "-- the course's data\nSELECT 1;\nSELECT *\nFROM nope;\nSELECT 2;\n"
	f.seen = nil
	if _, _, errw := psql(t, f, script); !strings.HasPrefix(errw, "ERROR:  relation") {
		t.Errorf("a plain pipe has no name: %q", errw)
	}
	f.seen = nil
	code, out, errw := psql(t, f, script, "-f", "-")
	want := "psql:<stdin>:4: ERROR:  relation \"nope\" does not exist\nLINE 2: FROM nope;\n             ^\n"
	if code != 0 || len(f.seen) != 3 || errw != want || strings.Count(out, "(2 rows)") != 2 {
		t.Errorf("a script goes on: %d %q\n%q\nwant\n%q", code, f.seen, errw, want)
	}
	if f.seen[0] != "SELECT 1;" {
		t.Errorf("the comment before the statement was sent: %q", f.seen[0])
	}
	f.seen = nil
	if code, out, _ = psql(t, f, script, "-v", "ON_ERROR_STOP=1"); code != 3 || len(f.seen) != 2 || strings.Count(out, "(2 rows)") != 1 {
		t.Errorf("a script stops: %d %q %q", code, f.seen, out)
	}
	f.seen = nil
	if code, _, _ := psql(t, f, `\set ON_ERROR_STOP on`+"\n"+script); code != 3 || len(f.seen) != 2 {
		t.Errorf(`\set ON_ERROR_STOP: %d %q`, code, f.seen)
	}

	// -1 (startup.c): ROLLBACK when a step failed and ON_ERROR_STOP is set,
	// else COMMIT
	for _, c := range []struct {
		what  string
		args  []string
		code  int
		end   string
		stdin string
	}{
		{"a script that stops", []string{"-1", "-v", "ON_ERROR_STOP=1"}, 3, "ROLLBACK", script},
		{"a script that goes on", []string{"-1"}, 0, "COMMIT", script},
		{"a -c that fails", []string{"-1", "-v", "ON_ERROR_STOP=1", "-c", "SELECT * FROM nope", "-c", "SELECT 1"}, 1, "ROLLBACK", ""},
		{"a file that is not there", []string{"-1", "-v", "ON_ERROR_STOP=1", "-f", "/nowhere/x.sql", "-c", "SELECT 1"}, 1, "ROLLBACK", ""},
		{"a backslash command it refuses", []string{"-1", "-v", "ON_ERROR_STOP=1", "-c", `\gset`, "-c", "SELECT 1"}, 1, "ROLLBACK", ""},
	} {
		f.seen = nil
		code, _, _ := psql(t, f, c.stdin, c.args...)
		if code != c.code || f.seen[0] != "BEGIN" || f.seen[len(f.seen)-1] != c.end || has(f.seen, "SELECT 1") && c.end == "ROLLBACK" {
			t.Errorf("-1, %s: %d %q", c.what, code, f.seen)
		}
	}
	// BEGIN itself fails: with ON_ERROR_STOP nothing more
	f2 := &fake{rules: []rule{{"BEGIN", []result{{err: &pgconn.PgError{Severity: "ERROR", Message: "no"}}}}}}
	if code, _, errw := psql(t, f2, "", "-1", "-v", "ON_ERROR_STOP=1", "-c", "SELECT 1"); code != 3 || len(f2.seen) != 1 || errw != "ERROR:  no\n" {
		t.Errorf("BEGIN fails: %d %q %q", code, f2.seen, errw)
	}

	// the connection: psql's exit code 2
	was := dial
	t.Cleanup(func() { dial = was })
	dial = func(context.Context, options, func(*pgconn.PgError)) (conn, error) {
		return nil, errors.New("dial tcp 127.0.0.1:7460: connect: connection refused")
	}
	var out2, errw2 strings.Builder
	if code := run(context.Background(), []string{"-c", "SELECT 1"}, strings.NewReader(""), &out2, &errw2); code != 2 || !strings.HasPrefix(errw2.String(), "psql: error: ") {
		t.Errorf("no connection: %d %q", code, errw2.String())
	}
}

func has(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// Ctrl-C or SIGTERM cancel the context: the script stops there, with
// psql's exit code 3
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fake{during: func(sql string) {
		if strings.Contains(sql, "pg_sleep") {
			cancel()
		}
	}}
	code, _, _ := psqlRun(t, ctx, f, "SELECT 1;\nSELECT pg_sleep(60);\nSELECT 2;\n")
	if code != 3 || len(f.seen) != 2 {
		t.Errorf("%d %q", code, f.seen)
	}
}

func TestReport(t *testing.T) {
	f := &fake{rules: []rule{{"f()", []result{{err: &pgconn.PgError{Severity: "ERROR", Message: `column "y" does not exist`,
		InternalQuery: "SELECT y FROM t", InternalPosition: 8, Hint: "Perhaps you meant x.", Where: "PL/pgSQL function f() line 3 at RETURN"}}}}}}
	_, _, errw := psql(t, f, "", "-c", "SELECT f()")
	want := "ERROR:  column \"y\" does not exist\nLINE 1: SELECT y FROM t\n               ^\nHINT:  Perhaps you meant x.\nQUERY:  SELECT y FROM t\nCONTEXT:  PL/pgSQL function f() line 3 at RETURN\n"
	if errw != want {
		t.Errorf("%q\nwant\n%q", errw, want)
	}
	// a notice: where the script is, and no CONTEXT
	f = &fake{}
	f.during = func(string) {
		f.notice(&pgconn.PgError{Severity: "NOTICE", Message: "relation exists, skipping", Where: "somewhere"})
	}
	if _, _, errw := psql(t, f, "\n\nCREATE TABLE IF NOT EXISTS t (x int);\n", "-f", "-"); errw != "psql:<stdin>:3: NOTICE:  relation exists, skipping\n" {
		t.Errorf("notice: %q", errw)
	}
}

func TestErrorPosition(t *testing.T) {
	long := "SELECT " + strings.Repeat("a, ", 30) + "nope FROM t"
	for _, c := range []struct {
		query string
		loc   int
		want  string
	}{
		{"SELECT 1;\r\nSELECT\tx", 19, "LINE 2: SELECT x\n               ^\n"},
		// a long line is cut to 60 columns around the place
		{long, strings.Index(long, "nope") + 1, "LINE 1: ..." + long[47:107] + "...\n" + strings.Repeat(" ", 61) + "^\n"},
		{"SELECT 1", 30, ""},
	} {
		if got := errorPosition(c.query, c.loc); got != c.want {
			t.Errorf("%q %d:\n%q\nwant\n%q", c.query, c.loc, got, c.want)
		}
	}
}

func TestFlags(t *testing.T) {
	f := &fake{}
	if code, out, _ := psql(t, f, "", "--version"); code != 0 || !strings.HasPrefix(out, "psql (kingo-pod's small psql) ") {
		t.Errorf("--version: %d %q", code, out)
	}
	if code, out, _ := psql(t, f, "", "--help"); code != 0 || !strings.Contains(out, `\dt`) || !strings.Contains(out, "--tuples-only") {
		t.Errorf("--help: %d %q", code, out)
	}
	for _, args := range [][]string{{"--nope"}, {"-v", "ECHO=all"}, {"-W"}, {"a", "b", "c"}} {
		if code, _, errw := psql(t, f, "", args...); code != 1 || !strings.Contains(errw, "kingo-pod's small psql knows") {
			t.Errorf("%v: %d %q", args, code, errw)
		}
	}
	// what only shapes the output: skipped with a warning, never an error
	if code, _, errw := psql(t, f, "", "-P", "pager=off", "-P", "null=(null)", "-c", "SELECT 1"); code != 0 || errw != "psql: kingo-pod's small psql skips -P null=(null): it only shapes the output\n" {
		t.Errorf("-P: %d %q", code, errw)
	}
	// what agents type: -X, -w, -qAtc, dbname and user as arguments
	o, code, done := parse([]string{"-X", "-w", "-qAtc", "SELECT 1", "-f", "x.sql", "classroom", "agent"}, io.Discard, io.Discard)
	if done || code != 0 || o.db != "classroom" || o.user != "agent" || !o.quiet || !o.unaligned || !o.tuplesOnly ||
		len(o.sources) != 2 || o.sources[0] != (source{"SELECT 1", false}) || o.sources[1] != (source{"x.sql", true}) {
		t.Errorf("parse: %+v %d %v", o, code, done)
	}
}

func TestSplit(t *testing.T) {
	script := "-- a comment first; it is dropped\nSELECT 1;\n\\dt public.*\nSELECT 'a;b', E'it\\'s;';\n" +
		"CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;\n" +
		"/* a; /* nested; */ */ SELECT \"x;y\" FROM t;\n" +
		"CREATE OR REPLACE FUNCTION g() RETURNS int LANGUAGE sql\nBEGIN ATOMIC\n  SELECT CASE WHEN true THEN 1 END;\n  SELECT 2;\nEND;\n" +
		"SELECT (1;\n2);\n" +
		"SELECT 3\n\\x\n, 4 \\gx\n" +
		"\\g\n" +
		"COPY t FROM STDIN;\n1\tx\n\\.\nCOPY (SELECT 1) TO STDOUT;\n" +
		"  \\q\nSELECT 5"
	var got []string
	for _, s := range split(script) {
		got = append(got, fmt.Sprintf("%d %q meta=%v x=%v again=%v copy=%d", s.line, s.text, s.meta, s.expanded, s.again, s.copy))
	}
	want := []string{
		`2 "SELECT 1;" meta=false x=false again=false copy=0`,
		`3 "dt public.*" meta=true x=false again=false copy=0`,
		`4 "SELECT 'a;b', E'it\\'s;';" meta=false x=false again=false copy=0`,
		`5 "CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;" meta=false x=false again=false copy=0`,
		`6 "/* a; /* nested; */ */ SELECT \"x;y\" FROM t;" meta=false x=false again=false copy=0`,
		`11 "CREATE OR REPLACE FUNCTION g() RETURNS int LANGUAGE sql\nBEGIN ATOMIC\n  SELECT CASE WHEN true THEN 1 END;\n  SELECT 2;\nEND;" meta=false x=false again=false copy=0`,
		`13 "SELECT (1;\n2);" meta=false x=false again=false copy=0`,
		`15 "x" meta=true x=false again=false copy=0`,
		`16 "SELECT 3\n, 4" meta=false x=true again=false copy=0`,
		`17 "" meta=false x=false again=true copy=0`,
		`18 "COPY t FROM STDIN;" meta=false x=false again=false copy=2`,
		`21 "COPY (SELECT 1) TO STDOUT;" meta=false x=false again=false copy=1`,
		`22 "q" meta=true x=false again=false copy=0`,
		`23 "SELECT 5" meta=false x=false again=false copy=0`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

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
		{"메일", "", "^(메일)$"},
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
	code, out, _ := psql(t, f, "", "-c", `\dt public.*`)
	want := "       List of relations\n Schema | Name  | Type  | Owner \n--------+-------+-------+-------\n public | sales | table | kingo\n(1 row)\n\n"
	if code != 0 || out != want {
		t.Errorf("\\dt: %d\n%q\nwant\n%q", code, out, want)
	}
	if q := f.seen[0]; !strings.Contains(q, "c.relkind IN ('r','p')") || !strings.Contains(q, `'^(public)$'`) || strings.Contains(q, "pg_table_is_visible") {
		t.Errorf("\\dt public.*: %s", q)
	}
	f.seen = nil
	psql(t, f, "", "-c", `\dt+ sales`)
	if q := f.seen[0]; !strings.Contains(q, `'^(sales)$'`) || !strings.Contains(q, "pg_table_is_visible") {
		t.Errorf("\\dt+ sales: %s", q)
	}

	// \d: the columns and the lines under the table in one round trip,
	// and no row count
	rel := result{query: true, cols: make([]column, 4), rows: [][]*string{{str("16390"), str("public"), str("orders"), str("r")}}}
	cols := result{query: true, cols: []column{{name: "Column"}, {name: "Type"}, {name: "Collation"}, {name: "Nullable"}, {name: "Default"}},
		rows: [][]*string{{str("id"), str("integer"), str(""), str("not null"), str("nextval('orders_id_seq'::regclass)")}}}
	idx := result{query: true, cols: make([]column, 5), rows: [][]*string{{str("orders_pkey"), str("t"), str("t"), str("CREATE UNIQUE INDEX orders_pkey ON public.orders USING btree (id)"), str("f")}}}
	cons := result{query: true, cols: make([]column, 3), rows: [][]*string{{str("c"), str("orders_id_check"), str("CHECK (id > 0)")}}}
	none := func(n int) result { return result{query: true, cols: make([]column, n)} }
	f = &fake{rules: []rule{{"c.relkind\nFROM", []result{rel}}, {"pg_attribute", []result{cols, idx, cons, none(2), none(3)}}}}
	code, out, errw := psql(t, f, "", "-c", `\d orders`)
	want = strings.Repeat(" ", 28) + "Table \"public.orders\"\n" +
		" Column |  Type   | Collation | Nullable |              Default               \n" +
		"--------+---------+-----------+----------+------------------------------------\n" +
		" id     | integer |           | not null | nextval('orders_id_seq'::regclass)\n" +
		"Indexes:\n    \"orders_pkey\" PRIMARY KEY, btree (id)\nCheck constraints:\n    \"orders_id_check\" CHECK (id > 0)\n\n"
	if code != 0 || out != want || len(f.seen) != 2 {
		t.Errorf("\\d orders: %d %d\n%q\nwant\n%q\n%s", code, len(f.seen), out, want, errw)
	}
	for _, q := range []string{"pg_attribute", "pg_index", "contype IN ('c', 'f')", "pg_trigger", "confrelid"} {
		if !strings.Contains(f.seen[len(f.seen)-1], q) {
			t.Errorf("\\d sends %s not in the same round trip as the columns", q)
		}
	}
	// a table without indexes: still no row count
	f = &fake{rules: []rule{{"c.relkind\nFROM", []result{rel}}, {"pg_attribute", []result{cols, none(5), none(3), none(2), none(3)}}}}
	if _, out, _ := psql(t, f, "", "-c", `\d orders`); strings.Contains(out, "row") {
		t.Errorf("\\d without indexes:\n%s", out)
	}

	// nothing found: psql's line, no failure
	f = &fake{rules: []rule{{"pg_class", []result{{query: true, cols: list.cols}}}}}
	if code, _, errw := psql(t, f, "", "-c", `\d nope`); code != 0 || errw != "Did not find any relation named \"nope\".\n" {
		t.Errorf("\\d nope: %d %q", code, errw)
	}

	// \x and \gx; what only shapes the output is skipped, even with ON_ERROR_STOP
	f = &fake{rules: []rule{{"SELECT", []result{ab}}}}
	code, out, errw = psql(t, f, "\\timing on\n\\pset null '-'\n\\x\nSELECT 1;\n\\x off\nSELECT 2 \\gx\n", "-v", "ON_ERROR_STOP=1", "-f", "-")
	if strings.Join(f.seen, "|") != "SELECT 1;|SELECT 2" {
		t.Errorf("\\gx sent: %q", f.seen)
	}
	if code != 0 || strings.Count(out, "-[ RECORD 1 ]") != 2 || !strings.Contains(out, "Expanded display is on.") ||
		errw != "psql:<stdin>:1: kingo-pod's small psql skips \\timing: it only shapes the output\npsql:<stdin>:2: kingo-pod's small psql skips \\pset: it only shapes the output\n" {
		t.Errorf("\\x, \\gx, \\timing: %d\n%s\n%s", code, out, errw)
	}

	// refused: one line, and an error
	code, _, errw = psql(t, &fake{}, "", "-c", `\gset`)
	if code != 1 || !strings.HasPrefix(errw, `kingo-pod's psql does not know \gset; use SQL. It knows SQL from -c`) || !strings.Contains(errw, `\gx and \q.`) {
		t.Errorf("\\gset: %d %q", code, errw)
	}
	// \q ends a script
	f = &fake{}
	if code, _, _ := psql(t, f, "SELECT 1;\n\\q\nSELECT 2;\n"); code != 0 || len(f.seen) != 1 {
		t.Errorf("\\q: %d %q", code, f.seen)
	}
}

func TestCopy(t *testing.T) {
	// -c COPY … TO STDOUT: the data, without the tag (it would land in the data)
	f := &fake{}
	if code, out, _ := psql(t, f, "", "-c", "COPY t TO STDOUT"); code != 0 || out != "1\tx\n2\ty\n" {
		t.Errorf("TO STDOUT: %d %q", code, out)
	}
	// -c COPY … FROM STDIN: the input, then the tag
	if code, out, _ := psql(t, f, "3\tz\n", "-c", "COPY t FROM STDIN"); code != 0 || out != "COPY 2\n" || f.copied != "3\tz\n" {
		t.Errorf("FROM STDIN: %d %q %q", code, out, f.copied)
	}
	// with other statements in the same -c: refused
	f.seen = nil
	if code, _, errw := psql(t, f, "", "-c", "CREATE TEMP TABLE t (x int); COPY t FROM STDIN"); code != 1 || len(f.seen) != 0 || !strings.Contains(errw, "only alone in a -c") {
		t.Errorf("COPY among others: %d %q %q", code, f.seen, errw)
	}
	// in a script: TO STDOUT runs; FROM STDIN is refused, and its data skipped
	f.seen = nil
	code, out, errw := psql(t, f, "COPY t FROM STDIN;\n1\tx\n\\.\nCOPY t TO STDOUT;\nSELECT 1;\n", "-f", "-")
	if code != 0 || len(f.seen) != 2 || f.seen[0] != "COPY t TO STDOUT;" || f.seen[1] != "SELECT 1;" || !strings.Contains(out, "1\tx\n") ||
		!strings.HasPrefix(errw, "psql:<stdin>:1: kingo-pod's small psql runs COPY … FROM STDIN only as a -c of its own") {
		t.Errorf("a script: %d %q %q %q", code, f.seen, out, errw)
	}
}

// -f reads a file; a missing one is psql's error
func TestFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "x.sql")
	os.WriteFile(file, []byte("SELECT 1;\n\nSELECT * FROM nope;\n"), 0o644)
	f := &fake{rules: []rule{{"nope", []result{{err: missing}}}}}
	code, _, errw := psql(t, f, "", "-v", "ON_ERROR_STOP=1", "-f", file)
	if code != 3 || !strings.HasPrefix(errw, "psql:"+file+":3: ERROR:  relation") {
		t.Errorf("%d %q", code, errw)
	}
	if code, _, errw := psql(t, f, "", "-f", filepath.Join(dir, "none.sql")); code != 1 || !strings.Contains(errw, "none.sql: no such file or directory") {
		t.Errorf("missing: %d %q", code, errw)
	}
}
