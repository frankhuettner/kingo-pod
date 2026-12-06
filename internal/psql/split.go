package psql

import "strings"

// statement is one statement of a script, or one backslash command, with
// the line it starts on.
type statement struct {
	text string
	line int
	meta bool
}

// split cuts a script as psql does: a statement ends at a semicolon outside
// quotes, dollar quotes and comments; a backslash at the start of a line,
// outside them, begins a command that ends with the line. What stays at
// the end without a semicolon is a statement too.
func split(script string) []statement {
	var out []statement
	var cur strings.Builder
	curLine := 0 // the line cur starts on, 0: empty
	r := []rune(script)
	line := 1
	flush := func() {
		if text := strings.TrimSpace(cur.String()); text != "" && !onlyComments(text) {
			out = append(out, statement{text: text, line: curLine})
		}
		cur.Reset()
		curLine = 0
	}
	add := func(s string) {
		if curLine == 0 && strings.TrimSpace(s) != "" {
			curLine = line
		}
		cur.WriteString(s)
	}
	atLineStart := true
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case atLineStart && c == '\\':
			end := i
			for end < len(r) && r[end] != '\n' {
				end++
			}
			out = append(out, statement{text: strings.TrimSpace(string(r[i:end])), line: line, meta: true})
			i = end
			continue
		case c == '\n':
			add("\n")
			line++
			i++
			atLineStart = true
			continue
		case c == ' ' || c == '\t' || c == '\r':
			add(string(c))
			i++
			continue // still at the line's start
		case c == ';':
			add(";")
			flush()
			i++
		case c == '-' && i+1 < len(r) && r[i+1] == '-':
			end := i
			for end < len(r) && r[end] != '\n' {
				end++
			}
			add(string(r[i:end]))
			i = end
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			end, depth := i+2, 1
			for end < len(r) && depth > 0 {
				switch {
				case r[end] == '/' && end+1 < len(r) && r[end+1] == '*':
					depth++
					end += 2
				case r[end] == '*' && end+1 < len(r) && r[end+1] == '/':
					depth--
					end += 2
				default:
					end++
				}
			}
			line += strings.Count(string(r[i:end]), "\n")
			add(string(r[i:end]))
			i = end
		case c == '\'' || c == '"':
			// E'…' takes backslash escapes
			escapes := c == '\'' && i > 0 && (r[i-1] == 'E' || r[i-1] == 'e') && (i < 2 || !identChar(r[i-2]))
			end := i + 1
			for end < len(r) {
				if escapes && r[end] == '\\' {
					end += 2
					continue
				}
				if r[end] == c {
					if end+1 < len(r) && r[end+1] == c { // '' or ""
						end += 2
						continue
					}
					end++
					break
				}
				end++
			}
			end = min(end, len(r))
			line += strings.Count(string(r[i:end]), "\n")
			add(string(r[i:end]))
			i = end
		case c == '$' && (i == 0 || !identChar(r[i-1])):
			tag, ok := dollarTag(r, i)
			if !ok {
				add("$")
				i++
				break
			}
			stop := len(r)
			if end := indexRunes(r, i+len(tag), tag); end >= 0 {
				stop = end + len(tag)
			}
			line += strings.Count(string(r[i:stop]), "\n")
			add(string(r[i:stop]))
			i = stop
		default:
			add(string(c))
			i++
		}
		atLineStart = false
	}
	flush()
	return out
}

// indexRunes is where tag stands in r from from on, or -1.
func indexRunes(r []rune, from int, tag []rune) int {
	for i := from; i+len(tag) <= len(r); i++ {
		if string(r[i:i+len(tag)]) == string(tag) {
			return i
		}
	}
	return -1
}

// dollarTag is the tag of a dollar quote at r[i] ($$ or $name$), in runes.
func dollarTag(r []rune, i int) ([]rune, bool) {
	j := i + 1
	for j < len(r) && r[j] != '$' {
		if !identChar(r[j]) || r[j] >= '0' && r[j] <= '9' && j == i+1 {
			return nil, false
		}
		j++
	}
	if j >= len(r) {
		return nil, false
	}
	return r[i : j+1], true
}

func identChar(c rune) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c > 127
}

// onlyComments reports whether text holds nothing but comments.
func onlyComments(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "--") {
			return false
		}
	}
	return true
}
