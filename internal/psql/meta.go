package psql

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// metaCommand is a backslash command kingo-pod's psql knows.
type metaCommand struct {
	name string
	run  func(s *session, ctx context.Context, arg string) error
}

// metaCommands are the backslash commands it runs; Knows names them.
var metaCommands []metaCommand

// shapeOnly are psql's commands that only shape the output: skipped with a
// warning, never an error, so that ON_ERROR_STOP does not stop on them.
var shapeOnly = []string{"timing", "pset", "t", "a", "C", "f", "H", "T"}

func init() {
	list := func(kinds string, index bool) func(*session, context.Context, string) error {
		return func(s *session, ctx context.Context, arg string) error { return s.relations(ctx, kinds, arg, index) }
	}
	metaCommands = []metaCommand{
		{"d", func(s *session, ctx context.Context, arg string) error {
			if arg == "" {
				return s.relations(ctx, "'r','p','v','m','S','f'", "", false)
			}
			return s.describe(ctx, arg)
		}},
		{"dt", list("'r','p'", false)},
		{"dv", list("'v'", false)},
		{"dm", list("'m'", false)},
		{"di", list("'i','I'", true)},
		{"ds", list("'S'", false)},
		{"dn", (*session).schemas},
		{"l", func(s *session, ctx context.Context, _ string) error {
			return s.list(ctx, `SELECT d.datname AS "Name", pg_catalog.pg_get_userbyid(d.datdba) AS "Owner",
  pg_catalog.pg_encoding_to_char(d.encoding) AS "Encoding", d.datcollate AS "Collate", d.datctype AS "Ctype",
  COALESCE(pg_catalog.array_to_string(d.datacl, E'\n'), '') AS "Access privileges"
FROM pg_catalog.pg_database d ORDER BY 1`, "List of databases")
		}},
		{"x", func(s *session, _ context.Context, arg string) error {
			on, ok := !s.o.expanded, true
			switch arg {
			case "":
			case "auto": // no terminal to measure: as off
				on = false
			default:
				on, ok = onOff(arg)
			}
			if !ok {
				return s.refuse(`\x: on, off or auto`)
			}
			s.o.expanded = on
			if !s.o.quiet {
				fmt.Fprintf(s.out, "Expanded display is %s.\n", onOffWord(on))
			}
			return nil
		}},
		{"set", func(s *session, _ context.Context, arg string) error {
			name, v, _ := strings.Cut(arg, " ")
			on, ok := onOff(strings.TrimSpace(v))
			if name != "ON_ERROR_STOP" || !ok {
				return s.refuse(`kingo-pod's small psql knows only \set ON_ERROR_STOP on|off`)
			}
			s.o.stop = on
			return nil
		}},
		{"g", func(s *session, ctx context.Context, arg string) error { return s.sendAgain(ctx, arg, false) }},
		{"gx", func(s *session, ctx context.Context, arg string) error { return s.sendAgain(ctx, arg, true) }},
		{"q", func(s *session, _ context.Context, _ string) error { s.quit = true; return nil }},
	}
}

// Knows is what kingo-pod's psql does, for --help, a refusal and AGENTS.md.
func Knows() string {
	names := make([]string, len(metaCommands))
	for i, m := range metaCommands {
		names[i] = `\` + m.name
	}
	return "SQL from -c, -f or a pipe, COPY … TO STDOUT and FROM STDIN, and the backslash commands " +
		strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// meta runs one backslash command (line without its backslash); an error
// is printed and returned.
func (s *session) meta(ctx context.Context, line string) error {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
	arg = strings.TrimSpace(arg)
	// psql's + (more columns) and S (system objects) change nothing here
	name := strings.TrimRight(cmd, "+S")
	name = cmp.Or(map[string]string{"quit": "q", "list": "l"}[name], name)
	switch i := slices.IndexFunc(metaCommands, func(m metaCommand) bool { return m.name == name }); {
	case i >= 0:
		return metaCommands[i].run(s, ctx, arg)
	case slices.Contains(shapeOnly, cmd):
		s.out.Flush()
		fmt.Fprintf(s.errw, "%skingo-pod's small psql skips \\%s: it only shapes the output\n", s.where, cmd)
		return nil
	}
	return s.refuse(`kingo-pod's psql does not know \` + cmd + `; use SQL. It knows ` + Knows() + ".")
}

// sendAgain is \g or \gx typed as a command of its own (a -c): the query
// sent last, again.
func (s *session) sendAgain(ctx context.Context, arg string, expanded bool) error {
	if arg != "" {
		return s.refuse(`kingo-pod's small psql runs \g without a file or a command`)
	}
	return s.again(ctx, expanded)
}

func onOffWord(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// query runs sql and returns its last result; an error is printed.
func (s *session) query(ctx context.Context, sql string) (result, error) {
	rs, err := s.queries(ctx, sql)
	if err != nil || len(rs) == 0 {
		return result{}, err
	}
	return rs[len(rs)-1], nil
}

// list prints the result of sql as a table with a title.
func (s *session) list(ctx context.Context, sql, title string) error {
	r, err := s.query(ctx, sql)
	if err == nil {
		s.print(r, frame{title: title}, false)
	}
	return err
}

// schemas is \dn.
func (s *session) schemas(ctx context.Context, pattern string) error {
	where := `n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'`
	if _, re := patternRegex(pattern); re != "" {
		where += " AND n.nspname OPERATOR(pg_catalog.~) " + literal(re) + " COLLATE pg_catalog.default"
	}
	return s.list(ctx, `SELECT n.nspname AS "Name", pg_catalog.pg_get_userbyid(n.nspowner) AS "Owner"
FROM pg_catalog.pg_namespace n WHERE `+where+` ORDER BY 1`, "List of schemas")
}

// relationWhere are the conditions of \d and \dt for a pattern, as psql's:
// without a schema in it only the relations the search path sees.
func relationWhere(pattern string) []string {
	where := []string{"n.nspname <> 'pg_catalog'", "n.nspname !~ '^pg_toast'", "n.nspname <> 'information_schema'"}
	schema, name := patternRegex(pattern)
	if name != "" {
		where = append(where, "c.relname OPERATOR(pg_catalog.~) "+literal(name)+" COLLATE pg_catalog.default")
	}
	if schema != "" {
		where = append(where, "n.nspname OPERATOR(pg_catalog.~) "+literal(schema)+" COLLATE pg_catalog.default")
	} else {
		where = append(where, "pg_catalog.pg_table_is_visible(c.oid)")
	}
	return where
}

// relations is \dt and its kin: the relations of kinds.
func (s *session) relations(ctx context.Context, kinds, pattern string, index bool) error {
	cols := `n.nspname AS "Schema", c.relname AS "Name",
  CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized view' WHEN 'i' THEN 'index'
    WHEN 'S' THEN 'sequence' WHEN 'f' THEN 'foreign table' WHEN 'p' THEN 'partitioned table' WHEN 'I' THEN 'partitioned index' END AS "Type",
  pg_catalog.pg_get_userbyid(c.relowner) AS "Owner"`
	from := `pg_catalog.pg_class c LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace`
	if index {
		cols += `, c2.relname AS "Table"`
		from += ` LEFT JOIN pg_catalog.pg_index i ON i.indexrelid = c.oid LEFT JOIN pg_catalog.pg_class c2 ON i.indrelid = c2.oid`
	}
	where := append([]string{"c.relkind IN (" + kinds + ")"}, relationWhere(pattern)...)
	r, err := s.query(ctx, "SELECT "+cols+"\nFROM "+from+"\nWHERE "+strings.Join(where, "\n  AND ")+"\nORDER BY 1, 2")
	if err != nil {
		return err
	}
	if len(r.rows) == 0 {
		s.notFound(pattern)
		return nil
	}
	s.print(r, frame{title: "List of relations"}, false)
	return nil
}

// notFound is psql's line when a pattern matches nothing.
func (s *session) notFound(pattern string) {
	s.out.Flush()
	if pattern == "" {
		fmt.Fprintln(s.errw, "Did not find any relations.")
	} else {
		fmt.Fprintf(s.errw, "Did not find any relation named %q.\n", pattern)
	}
}

var kindTitle = map[string]string{"r": "Table", "p": "Partitioned table", "v": "View", "m": "Materialized view", "S": "Sequence",
	"i": "Index", "I": "Partitioned index", "f": "Foreign table", "c": "Composite type", "t": "TOAST table"}

// describe is \d with a pattern: each relation's columns, and for a table
// its indexes, constraints, triggers and the tables that point to it, in
// one round trip per relation.
func (s *session) describe(ctx context.Context, pattern string) error {
	found, err := s.query(ctx, "SELECT c.oid, n.nspname, c.relname, c.relkind\nFROM pg_catalog.pg_class c LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace\nWHERE "+
		strings.Join(relationWhere(pattern), "\n  AND ")+"\nORDER BY 2, 3")
	if err != nil {
		return err
	}
	if len(found.rows) == 0 {
		s.notFound(pattern)
		return nil
	}
	for _, rel := range found.rows {
		oid, kind := value(rel[0]), value(rel[3])
		sql := `SELECT a.attname AS "Column", pg_catalog.format_type(a.atttypid, a.atttypmod) AS "Type",
  COALESCE((SELECT co.collname FROM pg_catalog.pg_collation co, pg_catalog.pg_type t
    WHERE co.oid = a.attcollation AND t.oid = a.atttypid AND a.attcollation <> t.typcollation), '') AS "Collation",
  CASE WHEN a.attnotnull THEN 'not null' ELSE '' END AS "Nullable",
  COALESCE(pg_catalog.pg_get_expr(d.adbin, d.adrelid, true), '') AS "Default"
FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE a.attrelid = ` + oid + ` AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`
		table := kind == "r" || kind == "p" || kind == "m"
		if table {
			sql += ";\n" + strings.ReplaceAll(footerSQL, "$1", oid)
		}
		rs, err := s.queries(ctx, sql)
		if err != nil {
			return err
		}
		var footers []string
		if table && len(rs) == 5 {
			footers = tableFooters(rs[1:])
		}
		s.print(rs[0], frame{title: fmt.Sprintf("%s \"%s.%s\"", kindTitle[kind], value(rel[1]), value(rel[2])), footers: footers, noCount: true}, false)
	}
	return nil
}

// footerSQL are \d's queries for the lines under a table ($1: its oid):
// indexes, check and foreign-key constraints, triggers, and the tables
// that point to it.
const footerSQL = `SELECT c2.relname, i.indisprimary, i.indisunique, pg_catalog.pg_get_indexdef(i.indexrelid, 0, true),
  EXISTS (SELECT 1 FROM pg_catalog.pg_constraint con WHERE con.conindid = i.indexrelid AND con.contype = 'u')
FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c2 ON c2.oid = i.indexrelid
WHERE i.indrelid = $1 ORDER BY i.indisprimary DESC, c2.relname;
SELECT contype, conname, pg_catalog.pg_get_constraintdef(oid, true) FROM pg_catalog.pg_constraint
WHERE conrelid = $1 AND contype IN ('c', 'f') ORDER BY 1, 2;
SELECT t.tgname, pg_catalog.pg_get_triggerdef(t.oid, true) FROM pg_catalog.pg_trigger t
WHERE t.tgrelid = $1 AND NOT t.tgisinternal ORDER BY 1;
SELECT conname, conrelid::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(oid, true)
FROM pg_catalog.pg_constraint WHERE confrelid = $1 AND contype = 'f' ORDER BY 1`

// tableFooters turns the results of footerSQL into psql's lines.
func tableFooters(rs []result) []string {
	var out []string
	part := func(head string, lines []string) {
		if len(lines) > 0 {
			out = append(out, head)
			for _, l := range lines {
				out = append(out, "    "+l)
			}
		}
	}
	var lines []string
	for _, row := range rs[0].rows { // indexes
		how := ""
		switch {
		case value(row[1]) == "t":
			how = "PRIMARY KEY, "
		case value(row[4]) == "t":
			how = "UNIQUE CONSTRAINT, "
		case value(row[2]) == "t":
			how = "UNIQUE, "
		}
		def := value(row[3])
		if _, using, ok := strings.Cut(def, " USING "); ok {
			def = using
		}
		lines = append(lines, fmt.Sprintf("%q %s%s", value(row[0]), how, def))
	}
	part("Indexes:", lines)
	for _, c := range []struct{ kind, head string }{{"c", "Check constraints:"}, {"f", "Foreign-key constraints:"}} {
		lines = nil
		for _, row := range rs[1].rows {
			if value(row[0]) == c.kind {
				lines = append(lines, fmt.Sprintf("%q %s", value(row[1]), value(row[2])))
			}
		}
		part(c.head, lines)
	}
	lines = nil
	for _, row := range rs[2].rows { // triggers: psql shows the definition after " TRIGGER "
		def := value(row[1])
		if _, after, ok := strings.Cut(def, " TRIGGER "); ok {
			def = after
		}
		lines = append(lines, def)
	}
	part("Triggers:", lines)
	lines = nil
	for _, row := range rs[3].rows {
		lines = append(lines, fmt.Sprintf("TABLE %q CONSTRAINT %q %s", value(row[1]), value(row[0]), value(row[2])))
	}
	part("Referenced by:", lines)
	return out
}

// patternRegex turns a psql pattern ("public.*", "sal?s", `"Mixed"`) into
// regular expressions for the schema and the name, "" for none: * is any
// text, ? one character, a dot splits the schema from the name, quotes
// keep case and dots, and everything else is folded to lower case.
func patternRegex(p string) (schema, name string) {
	if p == "" {
		return "", ""
	}
	parts := []string{""}
	quoted := false
	rs := []rune(p)
	for i := 0; i < len(rs); i++ {
		c, cur := rs[i], &parts[len(parts)-1]
		switch {
		case c == '"' && quoted && i+1 < len(rs) && rs[i+1] == '"':
			*cur += `"`
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
			*cur += regexp.QuoteMeta(string(c))
		case c == '.':
			parts = append(parts, "")
		case c == '*':
			*cur += ".*"
		case c == '?':
			*cur += "."
		default:
			*cur += regexp.QuoteMeta(strings.ToLower(string(c)))
		}
	}
	anchor := func(s string) string { return "^(" + s + ")$" }
	if len(parts) == 1 {
		return "", anchor(parts[0])
	}
	schema, name = anchor(parts[len(parts)-2]), anchor(parts[len(parts)-1])
	if parts[len(parts)-1] == "" { // "public.": the whole schema
		name = ""
	}
	return schema, name
}

// literal is s as an SQL string.
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
