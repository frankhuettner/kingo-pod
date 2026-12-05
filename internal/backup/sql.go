package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"slices"
	"strings"
)

// SQL sums what pg_dump writes (plain format) so that two dumps of the
// same state have the same sum:
//   - without the lines \restrict and \unrestrict, whose key pg_dump draws
//     anew each time (since PostgreSQL 16.10, for CVE-2025-8714);
//   - with each table's rows in any order: pg_dump writes them as they lie
//     on disk, and a row written again with the same values moves;
//   - without what noisy names: what an app writes by itself, such as
//     when its key was used last, and the tables whose rows the dump leaves
//     out, whose sequences it still sets.
//
// noisy names a table, whose rows and sequences do not count; with a *
// at the end, every table that starts so; a column, "flow.updated_at",
// which does not count in its table's rows; or a column with a value,
// "flow.user_id=\\N", whose rows with that value do not count (\N: NULL).
func SQL(noisy ...string) Summer { return &sqlSum{h: sha256.New(), noisy: noisy} }

// Counted are the lines of the dump that SQL(noisy) counts, as it counts
// them: without the rows of noisy tables and the setvals of their
// sequences, with noisy columns blank; each with its table ("public.x"),
// "" for a line between tables. Two dumps with the same sum have the same
// lines here, in any order: what tells two backups apart (test/apps).
func Counted(dump []byte, noisy ...string) [][2]string {
	var out [][2]string
	s := &sqlSum{h: sha256.New(), noisy: noisy, keep: func(table, line string) { out = append(out, [2]string{table, line}) }}
	s.Write(dump)
	s.Sum()
	return out
}

type sqlSum struct {
	h     hash.Hash
	noisy []string
	// keep gets each line that counts, with its table (Counted)
	keep  func(table, line string)
	table string           // of the rows that come (COPY … FROM stdin;)
	rest  []byte           // the start of a line that has not ended yet
	in    bool             // in a table's rows (COPY … FROM stdin;)
	skip  bool             // they do not count
	blank []int            // the columns of these rows that do not count
	when  map[int][]string // a row with one of these values does not count
	rows  [][16]byte
}

func (s *sqlSum) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			s.rest = append(s.rest, p...)
			break
		}
		line := p[:i]
		if len(s.rest) > 0 {
			s.rest = append(s.rest, line...)
			line = s.rest
		}
		s.line(line)
		s.rest = s.rest[:0]
		p = p[i+1:]
	}
	return n, nil
}

func (s *sqlSum) line(l []byte) {
	if s.in {
		if string(l) != `\.` {
			if !s.skip {
				if len(s.blank)+len(s.when) > 0 {
					fields := bytes.Split(l, []byte{'\t'})
					for i, vs := range s.when {
						if i < len(fields) && slices.Contains(vs, string(fields[i])) {
							return
						}
					}
					for _, i := range s.blank {
						if i < len(fields) {
							fields[i] = nil
						}
					}
					l = bytes.Join(fields, []byte{'\t'})
				}
				sum := sha256.Sum256(l)
				s.rows = append(s.rows, [16]byte(sum[:16]))
				if s.keep != nil {
					s.keep(s.table, string(l))
				}
			}
			return
		}
		slices.SortFunc(s.rows, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
		for _, r := range s.rows {
			s.h.Write(r[:])
		}
		s.in, s.skip, s.blank, s.when, s.rows = false, false, nil, nil, s.rows[:0]
	} else {
		text := string(l)
		switch {
		case strings.HasPrefix(text, `\restrict `), strings.HasPrefix(text, `\unrestrict `):
			return
		case strings.HasPrefix(text, "COPY ") && strings.HasSuffix(text, " FROM stdin;"):
			s.in, s.table = true, strings.Fields(text)[1]
			table := nameIn(s.table)
			s.skip = s.isNoisy(table, false)
			s.blank, s.when = s.columns(table, text)
		case strings.HasPrefix(text, "SELECT pg_catalog.setval('"):
			seq, _, _ := strings.Cut(strings.TrimPrefix(text, "SELECT pg_catalog.setval('"), "'")
			if s.isNoisy(nameIn(seq), true) {
				return
			}
		}
	}
	if s.keep != nil {
		s.keep("", string(l))
	}
	s.h.Write(l)
	s.h.Write([]byte{'\n'})
}

// nameIn is the table or sequence in "public.x" or `public."user"`.
func nameIn(s string) string {
	if !strings.HasPrefix(s, `"`) {
		if _, after, ok := strings.Cut(s, "."); ok {
			s = after
		}
	}
	return strings.Trim(s, `"`)
}

// columns are the places of the columns of table that noisy names, in the
// rows the COPY line copy brings ("COPY public.flow (name, …, updated_at)
// FROM stdin;"): blank, those that do not count, and when, those whose
// value makes a row not count: one or more per column (Metabase's
// setting.key, part 7b).
func (s *sqlSum) columns(table, copy string) (blank []int, when map[int][]string) {
	start, end := strings.IndexByte(copy, '('), strings.LastIndexByte(copy, ')')
	if start < 0 || end < start {
		return nil, nil
	}
	cols := strings.Split(copy[start+1:end], ", ")
	for _, n := range s.noisy {
		t, col, ok := strings.Cut(n, ".")
		if !ok || t != table {
			continue
		}
		col, value, isValue := strings.Cut(col, "=")
		i := slices.IndexFunc(cols, func(c string) bool { return strings.Trim(c, `"`) == col })
		switch {
		case i < 0:
		case isValue:
			if when == nil {
				when = map[int][]string{}
			}
			when[i] = append(when[i], value)
		default:
			blank = append(blank, i)
		}
	}
	return blank, when
}

// isNoisy reports whether the table name is in noisy; a sequence belongs
// to a table whose name it starts with, and an underscore after.
func (s *sqlSum) isNoisy(name string, sequence bool) bool {
	for _, n := range s.noisy {
		prefix, wild := strings.CutSuffix(n, "*")
		switch {
		case wild && strings.HasPrefix(name, prefix):
			return true
		case !wild && (name == n || sequence && strings.HasPrefix(name, n+"_")):
			return true
		}
	}
	return false
}

func (s *sqlSum) Sum() string {
	if len(s.rest) > 0 {
		s.line(s.rest)
		s.rest = nil
	}
	return hex.EncodeToString(s.h.Sum(nil))
}
