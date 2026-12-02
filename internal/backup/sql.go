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
// at the end, every table that starts so; or a column, "flow.updated_at",
// which does not count in its table's rows.
func SQL(noisy ...string) Summer { return &sqlSum{h: sha256.New(), noisy: noisy} }

type sqlSum struct {
	h     hash.Hash
	noisy []string
	rest  []byte // the start of a line that has not ended yet
	in    bool   // in a table's rows (COPY … FROM stdin;)
	skip  bool   // they do not count
	blank []int  // the columns of these rows that do not count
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
				if len(s.blank) > 0 {
					fields := bytes.Split(l, []byte{'\t'})
					for _, i := range s.blank {
						if i < len(fields) {
							fields[i] = nil
						}
					}
					l = bytes.Join(fields, []byte{'\t'})
				}
				sum := sha256.Sum256(l)
				s.rows = append(s.rows, [16]byte(sum[:16]))
			}
			return
		}
		slices.SortFunc(s.rows, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
		for _, r := range s.rows {
			s.h.Write(r[:])
		}
		s.in, s.skip, s.blank, s.rows = false, false, nil, s.rows[:0]
	} else {
		text := string(l)
		switch {
		case strings.HasPrefix(text, `\restrict `), strings.HasPrefix(text, `\unrestrict `):
			return
		case strings.HasPrefix(text, "COPY ") && strings.HasSuffix(text, " FROM stdin;"):
			s.in = true
			table := nameIn(strings.Fields(text)[1])
			s.skip = s.isNoisy(table, false)
			s.blank = s.columns(table, text)
		case strings.HasPrefix(text, "SELECT pg_catalog.setval('"):
			seq, _, _ := strings.Cut(strings.TrimPrefix(text, "SELECT pg_catalog.setval('"), "'")
			if s.isNoisy(nameIn(seq), true) {
				return
			}
		}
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
// rows the COPY line copy brings: "COPY public.flow (name, …, updated_at)".
func (s *sqlSum) columns(table, copy string) []int {
	var names []string
	for _, n := range s.noisy {
		if t, col, ok := strings.Cut(n, "."); ok && t == table {
			names = append(names, col)
		}
	}
	if len(names) == 0 {
		return nil
	}
	start, end := strings.IndexByte(copy, '('), strings.LastIndexByte(copy, ')')
	if start < 0 || end < start {
		return nil
	}
	var out []int
	for i, col := range strings.Split(copy[start+1:end], ", ") {
		if slices.Contains(names, strings.Trim(col, `"`)) {
			out = append(out, i)
		}
	}
	return out
}

// isNoisy reports whether the table name is in noisy; a sequence belongs
// to a table whose name it starts with, and an underscore after.
func (s *sqlSum) isNoisy(name string, sequence bool) bool {
	for _, n := range s.noisy {
		if strings.Contains(n, ".") {
			continue // a column
		}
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
