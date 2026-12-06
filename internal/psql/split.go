package psql

import (
	"strings"
)

// statement is one statement of a script, or one backslash command.
type statement struct {
	text     string
	line     int  // the line it ends on, which psql names in an error
	meta     bool // a backslash command; text without the backslash
	expanded bool // ended by \gx
	again    bool // \g or \gx with nothing before it: the last query again
	copy     copyKind
}

type copyKind int

const (
	noCopy  copyKind = iota
	copyOut          // COPY … TO STDOUT
	copyIn           // COPY … FROM STDIN (in a script, split skips its data)
)

// split cuts a script as psql's lexer does (psqlscan.l): a statement ends
// at a semicolon outside quotes, dollar quotes, comments and parentheses,
// and outside BEGIN … END in CREATE FUNCTION or PROCEDURE (BEGIN ATOMIC);
// whitespace and -- comments before a statement are dropped; a backslash
// outside quotes and comments begins a command that ends with the line,
// and \g or \gx sends what came before it. What stays at the end without
// a semicolon is a statement too.
func split(script string) []statement {
	sc := scanner{src: script, seg: -1, line: 1}
	sc.scan()
	return sc.out
}

type scanner struct {
	src          string
	out          []statement
	buf          strings.Builder // the statement's text before seg
	seg          int             // where its unsent text in src starts, -1: none yet
	line         int
	paren, begin int
	idents       [8]byte // psql's init_idents: a mark for each of the first 8 words
	words        int     // how many words of them
}

func (sc *scanner) pending() bool { return sc.buf.Len() > 0 || sc.seg >= 0 }

// start marks the statement's text as begun at i.
func (sc *scanner) start(i int) {
	if sc.seg < 0 {
		sc.seg = i
	}
}

// take ends the statement's text at end and returns it.
func (sc *scanner) take(end int) string {
	if sc.seg >= 0 {
		sc.buf.WriteString(sc.src[sc.seg:end])
	}
	text := sc.buf.String()
	sc.buf.Reset()
	sc.seg = -1
	return text
}

func (sc *scanner) scan() {
	src := sc.src
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n':
			sc.line++
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && strings.HasPrefix(src[i:], "--"):
			i = lineEnd(src, i)
		case c == '/' && strings.HasPrefix(src[i:], "/*"):
			sc.start(i)
			i = sc.comment(i)
		case c == '\'' || c == '"':
			sc.start(i)
			i = sc.quoted(i, false)
		case c == '$':
			sc.start(i)
			i = sc.dollar(i)
		case c == '(':
			sc.start(i)
			sc.paren++
			i++
		case c == ')':
			sc.start(i)
			sc.paren = max(sc.paren-1, 0)
			i++
		case c == ';':
			sc.start(i)
			i++
			if sc.paren == 0 && sc.begin == 0 {
				i = sc.end(i)
			}
		case c == '\\':
			i = sc.backslash(i)
		case c >= '0' && c <= '9':
			sc.start(i)
			for i < len(src) && (isIdent(src[i]) || src[i] == '.') {
				i++
			}
		case isIdentStart(c):
			sc.start(i)
			j := i + 1
			for j < len(src) && (isIdent(src[j]) || src[j] == '$') {
				j++
			}
			if j == i+1 && (c == 'E' || c == 'e') && j < len(src) && src[j] == '\'' {
				i = sc.quoted(j, true) // E'…' takes backslash escapes
				break
			}
			sc.word(strings.ToLower(src[i:j]))
			i = j
		default:
			sc.start(i)
			i++
		}
	}
	if sc.pending() {
		line := sc.line
		if strings.HasSuffix(src, "\n") {
			line-- // psql counts the lines it read
		}
		if text := strings.TrimRight(sc.take(len(src)), " \t\r\n"); text != "" {
			sc.out = append(sc.out, statement{text: text, line: line, copy: sc.copyKind()})
		}
	}
}

// end closes the statement at end (after its semicolon); after a COPY …
// FROM STDIN it skips the data, up to a line \. or the end.
func (sc *scanner) end(end int) int {
	st := statement{text: sc.take(end), line: sc.line, copy: sc.copyKind()}
	sc.out = append(sc.out, st)
	sc.idents, sc.words = [8]byte{}, 0
	if st.copy != copyIn {
		return end
	}
	i := lineEnd(sc.src, end)
	for i < len(sc.src) {
		i++ // the newline
		sc.line++
		next := lineEnd(sc.src, i)
		if strings.TrimRight(sc.src[i:next], "\r") == `\.` {
			return next
		}
		i = next
	}
	return i
}

// backslash runs to the end of the line: \g and \gx send the statement,
// any other command goes out as it is, and the statement goes on after it.
func (sc *scanner) backslash(i int) int {
	end := lineEnd(sc.src, i)
	cmd := strings.TrimSpace(sc.src[i+1 : end])
	before := ""
	if sc.pending() {
		before = sc.take(i)
		// a line that holds only the command adds no line to the statement
		// (mainloop.c, added_nl_pos)
		if b := strings.TrimRight(before, " \t"); strings.HasSuffix(b, "\n") {
			before = strings.TrimSuffix(b, "\n")
		}
	}
	switch cmd {
	case "g", "gx":
		text := strings.TrimRight(before, " \t\r\n")
		sc.out = append(sc.out, statement{text: text, line: sc.line, expanded: cmd == "gx", again: text == "", copy: sc.copyKind()})
		sc.idents, sc.words = [8]byte{}, 0
		sc.begin, sc.paren = 0, 0
	default:
		sc.out = append(sc.out, statement{text: cmd, line: sc.line, meta: true})
		if before != "" { // the statement goes on, as in psql's query buffer
			sc.buf.WriteString(before)
			sc.seg = end
		}
	}
	return end
}

// quoted skips a string or a quoted identifier at i; a doubled quote stays
// inside, and with escapes a backslash takes the next byte.
func (sc *scanner) quoted(i int, escapes bool) int {
	q := sc.src[i]
	j := i + 1
	for j < len(sc.src) {
		switch {
		case escapes && sc.src[j] == '\\':
			j += 2
			continue
		case sc.src[j] == q && j+1 < len(sc.src) && sc.src[j+1] == q:
			j += 2
			continue
		case sc.src[j] == q:
			j++
		default:
			j++
			continue
		}
		break
	}
	j = min(j, len(sc.src))
	sc.line += strings.Count(sc.src[i:j], "\n")
	return j
}

// comment skips a /* */ comment at i, nested as in PostgreSQL.
func (sc *scanner) comment(i int) int {
	j, depth := i+2, 1
	for j < len(sc.src) && depth > 0 {
		switch {
		case strings.HasPrefix(sc.src[j:], "/*"):
			depth++
			j += 2
		case strings.HasPrefix(sc.src[j:], "*/"):
			depth--
			j += 2
		default:
			j++
		}
	}
	j = min(j, len(sc.src))
	sc.line += strings.Count(sc.src[i:j], "\n")
	return j
}

// dollar skips a dollar quote at i ($$ … $$ or $tag$ … $tag$); a $ that
// begins none (a parameter such as $1) is just a character.
func (sc *scanner) dollar(i int) int {
	j := i + 1
	for j < len(sc.src) && sc.src[j] != '$' {
		if !isIdent(sc.src[j]) || j == i+1 && !isIdentStart(sc.src[j]) {
			return i + 1
		}
		j++
	}
	if j >= len(sc.src) {
		return i + 1
	}
	tag := sc.src[i : j+1]
	end := len(sc.src)
	if k := strings.Index(sc.src[j+1:], tag); k >= 0 {
		end = j + 1 + k + len(tag)
	}
	sc.line += strings.Count(sc.src[i:end], "\n")
	return end
}

// word tracks a word outside parentheses as psqlscan_track_identifier
// does: the first 8 for CREATE [OR REPLACE] FUNCTION|PROCEDURE and COPY …
// FROM STDIN (and, for kingo-pod, TO STDOUT), and BEGIN, CASE and END in
// a routine's body.
func (sc *scanner) word(w string) {
	if sc.paren != 0 {
		return
	}
	if sc.words < len(sc.idents) {
		sc.idents[sc.words] = marks[w]
		sc.words++
	}
	if id := sc.idents; id[0] == 'c' && (id[1] == 'f' || id[1] == 'p' || id[1] == 'o' && id[2] == 'r' && (id[3] == 'f' || id[3] == 'p')) {
		switch {
		case w == "begin":
			sc.begin++
		case w == "case" && sc.begin >= 1:
			sc.begin++
		case w == "end" && sc.begin > 0:
			sc.begin--
		}
	}
}

// copyKind is what the statement's first words say: COPY … FROM STDIN, or
// COPY … TO STDOUT (psqlscan_is_copy_from_stdin).
func (sc *scanner) copyKind() copyKind {
	id := sc.idents
	if id[0] != 'C' {
		return noCopy
	}
	for i := 1; i < len(id)-1; i++ {
		switch {
		case id[i] == 'F':
			if id[i+1] == 'S' {
				return copyIn
			}
			return noCopy
		case id[i] == 'T':
			if id[i+1] == 'S' {
				return copyOut
			}
			return noCopy
		}
	}
	return noCopy
}

// marks are the words psql notes, by the mark it notes (lower case for a
// routine, upper case for COPY)
var marks = map[string]byte{"create": 'c', "function": 'f', "procedure": 'p', "or": 'o', "replace": 'r',
	"copy": 'C', "from": 'F', "to": 'T', "stdin": 'S', "stdout": 'S'}

func lineEnd(s string, i int) int {
	if k := strings.IndexByte(s[i:], '\n'); k >= 0 {
		return i + k
	}
	return len(s)
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
func isIdent(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }
