package psql

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// meta runs one backslash command; an error is printed and returned.
func (s *session) meta(ctx context.Context, line string) error {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), `\`)), " ")
	arg = strings.TrimSpace(arg)
	// psql's + (more columns) and S (system objects) change nothing here
	name := strings.TrimRight(cmd, "+S")
	say := func(format string, a ...any) {
		if !s.o.quiet {
			fmt.Fprintf(s.out, format+"\n", a...)
		}
	}
	switch name {
	case "q", "quit":
		s.quit = true
	case "echo":
		fmt.Fprintln(s.out, unquote(arg))
	case "conninfo":
		i := s.c.info()
		fmt.Fprintf(s.out, "You are connected to database %q as user %q on host %q at port %q.\n", i.db, i.user, i.host, i.port)
	case "x":
		switch arg {
		case "":
			s.o.expanded = !s.o.expanded
		case "auto":
			s.o.expanded = false
		default:
			on, ok := onOff(arg)
			if !ok {
				return s.metaError(`\x: on, off or auto`)
			}
			s.o.expanded = on
		}
		say("Expanded display is %s.", map[bool]string{true: "on", false: "off"}[s.o.expanded])
	case "t":
		s.o.tuplesOnly = !s.o.tuplesOnly
		say("Tuples only is %s.", map[bool]string{true: "on", false: "off"}[s.o.tuplesOnly])
	case "a":
		s.o.unaligned = !s.o.unaligned
		say("Output format is %s.", map[bool]string{true: "unaligned", false: "aligned"}[s.o.unaligned])
	case "pset":
		key, value, _ := strings.Cut(arg, " ")
		if err := s.o.pset(key + "=" + strings.TrimSpace(value)); err != nil {
			return s.metaError(`\pset ` + arg + ": " + err.Error())
		}
	case "set":
		key, value, _ := strings.Cut(arg, " ")
		on, ok := onOff(strings.TrimSpace(value))
		if key != "ON_ERROR_STOP" || !ok {
			return s.metaError(`kingo-pod's psql knows only \set ON_ERROR_STOP on|off`)
		}
		s.o.stop = on
	case "d":
		if arg == "" {
			return s.relations(ctx, "'r','p','v','m','S','f'", arg, false)
		}
		return s.describe(ctx, arg)
	case "dt":
		return s.relations(ctx, "'r','p'", arg, false)
	case "dv":
		return s.relations(ctx, "'v'", arg, false)
	case "dm":
		return s.relations(ctx, "'m'", arg, false)
	case "ds":
		return s.relations(ctx, "'S'", arg, false)
	case "di":
		return s.relations(ctx, "'i','I'", arg, true)
	case "dn":
		where := `n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'`
		if _, re := patternRegex(arg); re != "" {
			where += " AND n.nspname OPERATOR(pg_catalog.~) " + literal(re) + " COLLATE pg_catalog.default"
		}
		return s.list(ctx, `SELECT n.nspname AS "Name", pg_catalog.pg_get_userbyid(n.nspowner) AS "Owner"
FROM pg_catalog.pg_namespace n WHERE `+where+` ORDER BY 1`, "List of schemas")
	case "l", "list":
		return s.list(ctx, `SELECT d.datname AS "Name", pg_catalog.pg_get_userbyid(d.datdba) AS "Owner",
  pg_catalog.pg_encoding_to_char(d.encoding) AS "Encoding", d.datcollate AS "Collate", d.datctype AS "Ctype",
  COALESCE(pg_catalog.array_to_string(d.datacl, E'\n'), '') AS "Access privileges"
FROM pg_catalog.pg_database d ORDER BY 1`, "List of databases")
	default:
		return s.metaError(`kingo-pod's psql does not know \` + cmd + `; use SQL. It knows ` + Knows + "")
	}
	return nil
}

// metaError says what is wrong with a backslash command, as an error.
func (s *session) metaError(msg string) error {
	fmt.Fprintf(s.errw, "%s%s\n", s.where, msg)
	return errors.New(msg)
}

// query runs sql and returns its one result; an error is printed.
func (s *session) query(ctx context.Context, sql string) (result, error) {
	rs := s.c.exec(ctx, sql)
	for _, r := range rs {
		if r.err != nil {
			s.printError(r.err, sql)
			return result{}, r.err
		}
	}
	if len(rs) == 0 {
		return result{}, errors.New("no result")
	}
	return rs[len(rs)-1], nil
}

// list prints the result of sql as a table with a title.
func (s *session) list(ctx context.Context, sql, title string) error {
	r, err := s.query(ctx, sql)
	if err != nil {
		return err
	}
	s.print(r, frame{title: title})
	return nil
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
func (s *session) relations(ctx context.Context, kinds, pattern string, table bool) error {
	cols := `n.nspname AS "Schema", c.relname AS "Name",
  CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized view' WHEN 'i' THEN 'index'
    WHEN 'S' THEN 'sequence' WHEN 'f' THEN 'foreign table' WHEN 'p' THEN 'partitioned table' WHEN 'I' THEN 'partitioned index' END AS "Type",
  pg_catalog.pg_get_userbyid(c.relowner) AS "Owner"`
	from := `pg_catalog.pg_class c LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace`
	if table {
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
	s.print(r, frame{title: "List of relations"})
	return nil
}

// notFound is psql's line when a pattern matches nothing.
func (s *session) notFound(pattern string) {
	if pattern == "" {
		fmt.Fprintln(s.errw, "Did not find any relations.")
	} else {
		fmt.Fprintf(s.errw, "Did not find any relation named %q.\n", pattern)
	}
}

var kindTitle = map[string]string{"r": "Table", "p": "Partitioned table", "v": "View", "m": "Materialized view", "S": "Sequence",
	"i": "Index", "I": "Partitioned index", "f": "Foreign table", "c": "Composite type", "t": "TOAST table"}

// describe is \d with a pattern: each relation's columns, and for a table
// its indexes and constraints.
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
		cols, err := s.query(ctx, `SELECT a.attname AS "Column", pg_catalog.format_type(a.atttypid, a.atttypmod) AS "Type",
  COALESCE((SELECT co.collname FROM pg_catalog.pg_collation co, pg_catalog.pg_type t
    WHERE co.oid = a.attcollation AND t.oid = a.atttypid AND a.attcollation <> t.typcollation), '') AS "Collation",
  CASE WHEN a.attnotnull THEN 'not null' ELSE '' END AS "Nullable",
  COALESCE(pg_catalog.pg_get_expr(d.adbin, d.adrelid, true), '') AS "Default"
FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE a.attrelid = `+oid+` AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`)
		if err != nil {
			return err
		}
		footers := []string{}
		if kind == "r" || kind == "p" || kind == "m" {
			if footers, err = s.tableFooters(ctx, oid); err != nil {
				return err
			}
		}
		s.print(cols, frame{title: fmt.Sprintf("%s \"%s.%s\"", kindTitle[kind], value(rel[1]), value(rel[2])), footers: footers})
	}
	return nil
}

// tableFooters are \d's lines under a table: its indexes, its check and
// foreign-key constraints, and the tables that point to it.
func (s *session) tableFooters(ctx context.Context, oid string) ([]string, error) {
	var out []string
	part := func(head, sql string, line func(row []*string) string) error {
		r, err := s.query(ctx, sql)
		if err != nil || len(r.rows) == 0 {
			return err
		}
		out = append(out, head)
		for _, row := range r.rows {
			out = append(out, "    "+line(row))
		}
		return nil
	}
	if err := part("Indexes:", `SELECT c2.relname, i.indisprimary, i.indisunique, pg_catalog.pg_get_indexdef(i.indexrelid, 0, true),
  EXISTS (SELECT 1 FROM pg_catalog.pg_constraint con WHERE con.conindid = i.indexrelid AND con.contype = 'u')
FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c2 ON c2.oid = i.indexrelid
WHERE i.indrelid = `+oid+` ORDER BY i.indisprimary DESC, c2.relname`, func(row []*string) string {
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
		return fmt.Sprintf("%q %s%s", value(row[0]), how, def)
	}); err != nil {
		return nil, err
	}
	for _, c := range []struct{ head, kind string }{{"Check constraints:", "c"}, {"Foreign-key constraints:", "f"}} {
		if err := part(c.head, `SELECT conname, pg_catalog.pg_get_constraintdef(oid, true) FROM pg_catalog.pg_constraint
WHERE conrelid = `+oid+` AND contype = '`+c.kind+`' ORDER BY 1`, func(row []*string) string {
			return fmt.Sprintf("%q %s", value(row[0]), value(row[1]))
		}); err != nil {
			return nil, err
		}
	}
	if err := part("Referenced by:", `SELECT conname, conrelid::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(oid, true)
FROM pg_catalog.pg_constraint WHERE confrelid = `+oid+` AND contype = 'f' ORDER BY 1`, func(row []*string) string {
		return fmt.Sprintf("TABLE %q CONSTRAINT %q %s", value(row[1]), value(row[0]), value(row[2]))
	}); err != nil {
		return nil, err
	}
	return out, nil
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

// unquote is \echo's argument without its single quotes.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
