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
//   - without the rows of the tables in noisy, and their sequences: what an
//     app writes by itself, such as when its key was used last, and the
//     tables whose rows the dump leaves out, whose sequences it still sets.
//
// A name in noisy that ends in * stands for every table that starts so.
func SQL(noisy ...string) Summer { return &sqlSum{h: sha256.New(), noisy: noisy} }

type sqlSum struct {
	h     hash.Hash
	noisy []string
	rest  []byte // the start of a line that has not ended yet
	in    bool   // in a table's rows (COPY … FROM stdin;)
	skip  bool   // they do not count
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
				sum := sha256.Sum256(l)
				s.rows = append(s.rows, [16]byte(sum[:16]))
			}
			return
		}
		slices.SortFunc(s.rows, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
		for _, r := range s.rows {
			s.h.Write(r[:])
		}
		s.in, s.skip, s.rows = false, false, s.rows[:0]
	} else {
		text := string(l)
		switch {
		case strings.HasPrefix(text, `\restrict `), strings.HasPrefix(text, `\unrestrict `):
			return
		case strings.HasPrefix(text, "COPY ") && strings.HasSuffix(text, " FROM stdin;"):
			s.in = true
			s.skip = s.isNoisy(nameIn(strings.Fields(text)[1]), false)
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
