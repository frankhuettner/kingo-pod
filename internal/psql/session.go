package psql

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mattn/go-runewidth"
)

// session runs the sources over one connection.
type session struct {
	o        options
	c        conn
	out      *bufio.Writer // flushed after each result and before each message
	errw     io.Writer
	in       io.Reader // the input: a script, or COPY's data
	terminal bool      // the input is a terminal
	where    string    // "psql:<file>:<line>: " in a script, for its messages
	last     string    // the query sent last, for \g alone
	quit     bool      // \q
}

// run runs every -c and -f in order, or the input when there is none, and
// returns psql's exit code (startup.c): that of the last one run. With -1
// they run in one transaction, given up when one failed and ON_ERROR_STOP
// is set.
func (s *session) run(ctx context.Context) int {
	if s.o.single && s.simple(ctx, "BEGIN") != nil && s.o.stop {
		return exitScript
	}
	list := s.o.sources
	if s.o.list {
		list = append([]source{{text: `\l`}}, list...)
	}
	if len(list) == 0 {
		list = []source{{text: "", file: true}} // the input, unnamed
	}
	code := 0
	for _, src := range list {
		if src.file {
			code = s.file(ctx, src.text)
		} else {
			code = s.command(ctx, src.text)
		}
		if s.c.lost() {
			s.out.Flush()
			fmt.Fprintln(s.errw, "psql: error: the connection to the server was lost")
			return exitConn
		}
		if s.quit || ctx.Err() != nil || code != 0 && s.o.stop {
			break
		}
	}
	if s.o.single {
		end := "COMMIT"
		if code != 0 && s.o.stop {
			end = "ROLLBACK"
		}
		if s.simple(ctx, end) != nil && s.o.stop {
			return exitScript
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
		err = s.meta(ctx, t[1:])
	} else {
		sts := split(text)
		switch copies := countCopies(sts); {
		case copies == 1 && len(sts) == 1:
			err = s.copy(ctx, sts[0].copy, text)
		case copies > 0:
			err = s.refuse("kingo-pod's small psql runs a COPY … FROM STDIN or TO STDOUT only alone in a -c")
		default:
			err = s.sql(ctx, text, false)
		}
	}
	if err != nil {
		return exitFail
	}
	return 0
}

func countCopies(sts []statement) int {
	n := 0
	for _, st := range sts {
		if st.copy != noCopy {
			n++
		}
	}
	return n
}

// file is one -f, or the input ("-"), or the input without -f (""): its
// statements one by one. Its messages name the file and the line, as
// psql's do when it has a name for the input (pset.inputfile).
func (s *session) file(ctx context.Context, name string) int {
	r, label := s.in, "<stdin>"
	if name != "-" && name != "" {
		f, err := os.Open(name)
		if err != nil {
			s.out.Flush()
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
		if s.where = ""; name != "" {
			s.where = fmt.Sprintf("psql:%s:%d: ", label, st.line)
		}
		var err error
		switch {
		case st.meta:
			err = s.meta(ctx, st.text)
		case st.copy == copyIn:
			err = s.refuse("kingo-pod's small psql runs COPY … FROM STDIN only as a -c of its own, with the data on its input: psql -c 'COPY … FROM STDIN' < data.csv")
		case st.again:
			err = s.again(ctx, st.expanded)
		case st.copy == copyOut:
			err = s.copy(ctx, copyOut, st.text)
		default:
			err = s.sql(ctx, st.text, st.expanded)
		}
		if s.quit || s.c.lost() {
			return 0
		}
		if ctx.Err() != nil || err != nil && s.o.stop { // Ctrl-C ends a script (mainloop.c)
			return exitScript
		}
	}
	return 0
}

// again is \g alone: the query sent last, once more.
func (s *session) again(ctx context.Context, expanded bool) error {
	if s.last == "" {
		return s.refuse(`\g: there is no query to run again`)
	}
	return s.sql(ctx, s.last, expanded)
}

// sql runs one query and prints each result as it comes; an error is
// printed and returned.
func (s *session) sql(ctx context.Context, text string, expanded bool) error {
	s.last = text
	var failed error
	s.c.exec(ctx, text, func(r result) {
		if r.err != nil {
			s.printError(r.err, text)
			failed = r.err
			return
		}
		s.print(r, frame{}, expanded)
	})
	return failed
}

// copy runs a COPY with the terminal's streams, as psql does: the data of
// TO STDOUT goes to the output without the tag; FROM STDIN reads the input
// and says the tag.
func (s *session) copy(ctx context.Context, kind copyKind, text string) error {
	s.last = text
	var tag string
	var err error
	if kind == copyIn {
		if s.terminal {
			return s.refuse("COPY … FROM STDIN takes its data from the input, from a pipe or a file: psql -c 'COPY … FROM STDIN' < data.csv")
		}
		tag, err = s.c.copyFrom(ctx, s.in, text)
	} else {
		_, err = s.c.copyTo(ctx, s.out, text)
	}
	if err != nil {
		s.printError(err, text)
		return err
	}
	if tag != "" && !s.o.quiet {
		fmt.Fprintln(s.out, tag)
	}
	s.out.Flush()
	return nil
}

// simple runs sql and prints only an error (BEGIN, COMMIT of -1).
func (s *session) simple(ctx context.Context, sql string) error {
	_, err := s.queries(ctx, sql)
	return err
}

// queries runs sql and returns its results; an error is printed.
func (s *session) queries(ctx context.Context, sql string) ([]result, error) {
	var out []result
	var failed error
	s.c.exec(ctx, sql, func(r result) {
		if r.err != nil {
			s.printError(r.err, sql)
			failed = r.err
		}
		out = append(out, r)
	})
	return out, failed
}

// refuse prints why kingo-pod's psql does not do something, as an error.
func (s *session) refuse(msg string) error {
	s.out.Flush()
	fmt.Fprintf(s.errw, "%s%s\n", s.where, msg)
	return errors.New(msg)
}

// notice prints the server's notice as psql does, where the script is.
func (s *session) notice(n *pgconn.PgError) { s.report(n, "", false) }

// printError prints err; a server's error as libpq writes it.
func (s *session) printError(err error, query string) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		s.report(pe, query, true)
		return
	}
	s.out.Flush()
	fmt.Fprintf(s.errw, "%spsql: error: %v\n", s.where, err)
}

// report writes a server's message as pqBuildErrorMessage3 does: the
// severity and message, the place in the query (or in the internal query)
// as LINE n with a caret, DETAIL, HINT, QUERY, and for an error CONTEXT.
func (s *session) report(pe *pgconn.PgError, query string, isError bool) {
	var b strings.Builder
	b.WriteString(s.where + pe.Severity + ":  " + pe.Message + "\n")
	q, pos := query, int(pe.Position)
	if pos == 0 {
		q, pos = pe.InternalQuery, int(pe.InternalPosition)
	}
	if pos > 0 && q != "" {
		b.WriteString(errorPosition(q, pos))
	}
	for _, f := range []struct{ name, value string }{{"DETAIL", pe.Detail}, {"HINT", pe.Hint}, {"QUERY", pe.InternalQuery}} {
		if f.value != "" {
			b.WriteString(f.name + ":  " + f.value + "\n")
		}
	}
	if isError && pe.Where != "" {
		b.WriteString("CONTEXT:  " + pe.Where + "\n")
	}
	s.out.Flush()
	io.WriteString(s.errw, b.String())
}

// errorPosition is libpq's reportErrorPosition: the line of query that
// holds the 1-based character loc, cut to 60 columns around it, and a
// caret under it.
func errorPosition(query string, loc int) string {
	const display, minRightCut = 60, 10
	loc--
	rs := []rune(query)
	if loc < 0 {
		return ""
	}
	scr := make([]int, len(rs)+1) // the screen column of each character
	line, ibeg, iend, off, cno := 1, 0, -1, 0, 0
	for ; cno < len(rs); cno++ {
		scr[cno] = off
		switch ch := rs[cno]; {
		case ch == '\t':
			rs[cno] = ' '
		case ch == '\r' || ch == '\n':
			if cno >= loc {
				iend = cno
			} else {
				if ch == '\r' || cno == 0 || rs[cno-1] != '\r' {
					line++
				}
				ibeg = cno + 1
			}
		}
		if iend >= 0 {
			break
		}
		off += max(runewidth.RuneWidth(rs[cno]), 1)
	}
	if iend < 0 {
		iend = cno
		scr[iend] = off
	}
	if loc > cno {
		return ""
	}
	begTrunc, endTrunc := false, false
	if scr[iend]-scr[ibeg] > display {
		if scr[ibeg]+display >= scr[loc]+minRightCut {
			for scr[iend]-scr[ibeg] > display {
				iend--
			}
			endTrunc = true
		} else {
			for scr[loc]+minRightCut < scr[iend] {
				iend--
				endTrunc = true
			}
			for scr[iend]-scr[ibeg] > display {
				ibeg++
				begTrunc = true
			}
		}
	}
	prefix := fmt.Sprintf("LINE %d: ", line)
	if begTrunc {
		prefix += "..."
	}
	text := string(rs[ibeg:iend])
	if endTrunc {
		text += "..."
	}
	return prefix + text + "\n" + strings.Repeat(" ", len(prefix)+scr[loc]-scr[ibeg]) + "^\n"
}
