package psql

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// session runs the sources over one connection.
type session struct {
	o         options
	c         conn
	out, errw io.Writer
	quit      bool // \q
	where     string
}

// run runs every -c and -f in order, or the input when there is none, and
// returns psql's exit code: that of the last one run, as psql does.
func (s *session) run(ctx context.Context, in io.Reader) int {
	if s.o.single {
		s.c.exec(ctx, "BEGIN")
	}
	list := s.o.sources
	if s.o.list {
		list = append(sources{{text: `\l`}}, list...)
	}
	if len(s.o.sources) == 0 && !s.o.list {
		list = sources{{text: "-", file: true}}
	}
	code := 0
	for _, src := range list {
		if src.file {
			code = s.file(ctx, src.text, in)
		} else {
			code = s.command(ctx, src.text)
		}
		if s.c.lost() {
			fmt.Fprintln(s.errw, "psql: error: the connection to the server was lost")
			return exitConn
		}
		if s.quit || code != 0 && s.o.stop {
			break
		}
	}
	if s.o.single {
		if code != 0 && s.o.stop {
			s.c.exec(ctx, "ROLLBACK")
		} else {
			s.c.exec(ctx, "COMMIT")
		}
	}
	return code
}

// command is one -c: one backslash command, or SQL sent as it is (several
// statements in it go as one query, as with psql).
func (s *session) command(ctx context.Context, text string) int {
	s.where = ""
	var err error
	if t := strings.TrimSpace(text); strings.HasPrefix(t, `\`) {
		err = s.meta(ctx, t)
	} else {
		err = s.sql(ctx, text, 1)
	}
	if err != nil {
		return exitFail
	}
	return 0
}

// file is one -f, or the input ("-"): its statements one by one.
func (s *session) file(ctx context.Context, name string, in io.Reader) int {
	r, label := in, "<stdin>"
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintf(s.errw, "psql: error: %s: %v\n", name, errors.Unwrap(err))
			return exitFail
		}
		defer f.Close()
		r, label = f, name
	}
	data, err := io.ReadAll(r)
	if err != nil {
		fmt.Fprintf(s.errw, "psql: error: %s: %v\n", label, err)
		return exitFail
	}
	for _, st := range split(string(data)) {
		s.where = fmt.Sprintf("psql:%s:%d: ", label, st.line)
		var err error
		if st.meta {
			err = s.meta(ctx, st.text)
		} else {
			err = s.sql(ctx, st.text, st.line)
		}
		if s.quit || s.c.lost() {
			return 0
		}
		if err != nil && s.o.stop {
			return exitScript
		}
	}
	return 0
}

// sql runs one query and prints what comes back; an error is printed and
// returned.
func (s *session) sql(ctx context.Context, text string, line int) error {
	var failed error
	for _, r := range s.c.exec(ctx, text) {
		if r.err != nil {
			s.printError(r.err, text)
			failed = r.err
			continue
		}
		s.print(r, frame{})
	}
	return failed
}

// printError says an error as psql does, with the line and a caret under
// the place the server names.
func (s *session) printError(err error, query string) {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		fmt.Fprintf(s.errw, "%spsql: error: %v\n", s.where, err)
		return
	}
	fmt.Fprintf(s.errw, "%s%s:  %s\n", s.where, pe.Severity, pe.Message)
	if pe.Position > 0 {
		if n, text, col, ok := place(query, int(pe.Position)); ok {
			prefix := fmt.Sprintf("LINE %d: ", n)
			fmt.Fprintf(s.errw, "%s%s\n%s^\n", prefix, text, strings.Repeat(" ", len(prefix)+col))
		}
	}
	if pe.Detail != "" {
		fmt.Fprintf(s.errw, "DETAIL:  %s\n", pe.Detail)
	}
	if pe.Hint != "" {
		fmt.Fprintf(s.errw, "HINT:  %s\n", pe.Hint)
	}
}

// place finds the 1-based character pos of query: its line's number and
// text, and the column, in characters, within it.
func place(query string, pos int) (n int, text string, col int, ok bool) {
	runes := []rune(query)
	if pos < 1 || pos > len(runes)+1 {
		return 0, "", 0, false
	}
	start, n := 0, 1
	for i := 0; i < pos-1; i++ {
		if runes[i] == '\n' {
			start, n = i+1, n+1
		}
	}
	end := start
	for end < len(runes) && runes[end] != '\n' {
		end++
	}
	return n, string(runes[start:end]), pos - 1 - start, true
}
