package psql

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

// frame is what goes around a table besides its rows: a title above (the
// backslash commands' "List of relations"), lines below (\d's "Indexes:"),
// and whether psql's "(N rows)" is left out (\d).
type frame struct {
	title   string
	footers []string
	noCount bool
}

// print writes r as psql's printQuery does in the format of the options,
// expanded (-x, \x) or for this one query (\gx): a command's tag, or a
// table aligned (psql's default), unaligned (-A), as CSV, or a field per
// line; then the tag of an INSERT, UPDATE or DELETE … RETURNING. The
// output is flushed after each result.
func (s *session) print(r result, f frame, expanded bool) {
	defer s.out.Flush()
	o := s.o
	o.expanded = o.expanded || expanded
	if !r.query {
		if r.tag != "" && !o.quiet {
			fmt.Fprintln(s.out, r.tag)
		}
		return
	}
	// footers_with_default: the row count, but not under records (only
	// "(0 rows)"), nor with -t
	if !f.noCount && f.footers == nil && (!o.expanded || len(r.rows) == 0) {
		f.footers = []string{rowCount(len(r.rows))}
	}
	if o.tuplesOnly {
		f = frame{}
	}
	var b strings.Builder
	switch {
	case o.csv && o.expanded:
		for _, row := range r.rows {
			for i, c := range r.cols {
				b.WriteString(csvField(c.name) + "," + csvField(value(row[i])) + "\n")
			}
		}
	case o.csv:
		unaligned(&b, r, o, frame{}, ",", csvField)
	case o.expanded && o.unaligned:
		unalignedRecords(&b, r, o, f)
	case o.expanded:
		records(&b, r, o, f)
	case o.unaligned:
		unaligned(&b, r, o, f, o.sep, func(s string) string { return s })
	default:
		aligned(&b, r, o, f)
	}
	s.out.WriteString(b.String())
	if t := r.tag; !o.quiet && (strings.HasPrefix(t, "INSERT") || strings.HasPrefix(t, "UPDATE") || strings.HasPrefix(t, "DELETE")) {
		fmt.Fprintln(s.out, t)
	}
}

func rowCount(n int) string {
	if n == 1 {
		return "(1 row)"
	}
	return fmt.Sprintf("(%d rows)", n)
}

func value(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func width(s string) int { return runewidth.StringWidth(s) }

// shown are the lines of s as the aligned formats show them (pg_wcsformat):
// a line break starts a new line, \r shows as \r, a tab as spaces up to
// the next column of 8, any other control character as \xNN, or \uNNNN
// above ASCII.
func shown(s string) []string {
	var lines []string
	var b strings.Builder
	w := 0
	for _, r := range s {
		switch {
		case r == '\n':
			lines = append(lines, b.String())
			b.Reset()
			w = 0
		case r == '\r':
			b.WriteString(`\r`)
			w += 2
		case r == '\t':
			for {
				b.WriteByte(' ')
				if w++; w%8 == 0 {
					break
				}
			}
		case r < 0x80 && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02X`, r)
			w += 4
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\u%04X`, r)
			w += 6
		default:
			b.WriteRune(r)
			w += runewidth.RuneWidth(r)
		}
	}
	return append(lines, b.String())
}

// aligned is psql's default: a header centered over each column, a rule,
// the rows with " | " between the columns, numbers on the right, a "+" at
// the end of each line of a value that goes on in the next one, and a
// blank line after the table (print_aligned_text).
func aligned(b *strings.Builder, r result, o options, f frame) {
	n := len(r.cols)
	widths := make([]int, n)
	names := make([]string, n)
	for i, c := range r.cols {
		names[i] = strings.Join(shown(c.name), " ")
		widths[i] = width(names[i])
	}
	cells := make([][][]string, len(r.rows)) // row, column, line
	for ri, row := range r.rows {
		cells[ri] = make([][]string, n)
		for i := range n {
			cells[ri][i] = shown(value(row[i]))
			for _, l := range cells[ri][i] {
				widths[i] = max(widths[i], width(l))
			}
		}
	}
	total := 3*n - 1
	for _, wd := range widths {
		total += wd
	}
	if f.title != "" {
		b.WriteString(strings.Repeat(" ", max(total-width(f.title), 0)/2) + f.title + "\n")
	}
	if !o.tuplesOnly {
		b.WriteByte(' ')
		for i, name := range names {
			pad := widths[i] - width(name)
			b.WriteString(strings.Repeat(" ", pad/2) + name + strings.Repeat(" ", (pad+1)/2))
			if i < n-1 {
				b.WriteString(" | ")
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
		for i, wd := range widths {
			if i > 0 {
				b.WriteByte('+')
			}
			b.WriteString(strings.Repeat("-", wd+2))
		}
		b.WriteByte('\n')
	}
	for _, row := range cells {
		height := 1
		for _, lines := range row {
			height = max(height, len(lines))
		}
		for k := range height {
			b.WriteByte(' ')
			for i, lines := range row {
				text := ""
				if k < len(lines) {
					text = lines[k]
				}
				more, last := k < len(lines)-1, i == n-1
				pad := strings.Repeat(" ", widths[i]-width(text))
				switch {
				case r.cols[i].right:
					b.WriteString(pad + text)
				case last && !more:
					b.WriteString(text)
				default:
					b.WriteString(text + pad)
				}
				switch {
				case last && more:
					b.WriteByte('+')
				case last:
				case more:
					b.WriteString("+| ")
				default:
					b.WriteString(" | ")
				}
			}
			b.WriteByte('\n')
		}
	}
	for _, foot := range f.footers {
		b.WriteString(foot + "\n")
	}
	b.WriteByte('\n')
}

// unaligned is -A (sep and fields as they are) and --csv (",", quoted):
// the header first, a row per line, then the footers (print_unaligned_text).
func unaligned(b *strings.Builder, r result, o options, f frame, sep string, field func(string) string) {
	if f.title != "" {
		b.WriteString(f.title + "\n")
	}
	line := func(n int, at func(int) string) {
		for i := range n {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(field(at(i)))
		}
		b.WriteByte('\n')
	}
	if !o.tuplesOnly {
		line(len(r.cols), func(i int) string { return r.cols[i].name })
	}
	for _, row := range r.rows {
		line(len(row), func(i int) string { return value(row[i]) })
	}
	for _, foot := range f.footers {
		b.WriteString(foot + "\n")
	}
}

// csvField quotes a field as psql's csv_print_field does: one with a comma,
// a quote or a line break, and the end-of-data mark \. .
func csvField(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") || s == `\.` {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// records is -x: each row as a record, a field per line, as psql's
// print_aligned_vertical does: the values' column at least as wide as the
// record line, a column for "+" when a value goes on in the next line,
// and with -t rules between the records in place of "-[ RECORD n ]".
func records(b *strings.Builder, r result, o options, f frame) {
	hw, dw, multi := 0, 0, false
	for _, c := range r.cols {
		hw = max(hw, width(c.name))
	}
	for _, row := range r.rows {
		for _, v := range row {
			lines := shown(value(v))
			multi = multi || len(lines) > 1
			for _, l := range lines {
				dw = max(dw, width(l))
			}
		}
	}
	if !o.tuplesOnly {
		sw := 3 // " | "
		if multi {
			sw++
		}
		dw = max(dw, len(fmt.Sprint(len(r.rows)))+12-hw-sw) // "-[ RECORD  ]"
	}
	if f.title != "" {
		b.WriteString(f.title + "\n")
	}
	for ri, row := range r.rows {
		switch {
		case !o.tuplesOnly:
			b.WriteString(recordLine(ri+1, hw, dw))
		case ri > 0:
			b.WriteString(recordLine(0, hw, dw))
		}
		for i, c := range r.cols {
			lines := shown(value(row[i]))
			for k, l := range lines {
				name := ""
				if k == 0 {
					name = c.name
				}
				b.WriteString(name + strings.Repeat(" ", hw-width(name)) + " | " + l)
				if k < len(lines)-1 {
					b.WriteString(strings.Repeat(" ", max(dw-width(l), 0)) + "+")
				}
				b.WriteByte('\n')
			}
		}
	}
	for _, foot := range f.footers {
		b.WriteString(foot + "\n")
	}
	b.WriteByte('\n')
}

// recordLine is psql's line above a record, "-[ RECORD n ]" (n 0: a plain
// rule), laid over the rule of the names' width, "+", and the values'
// (print_aligned_vertical_line).
func recordLine(n, hw, dw int) string {
	head := "-"
	if n > 0 {
		head += fmt.Sprintf("[ RECORD %d ]", n)
	}
	rule := strings.Repeat("-", hw) + "-+-" + strings.Repeat("-", dw)
	return head + rule[min(len(head), len(rule)):] + "\n"
}

// unalignedRecords is -x with -A: name, separator, value per line, a
// blank line between the records (print_unaligned_vertical).
func unalignedRecords(b *strings.Builder, r result, o options, f frame) {
	if f.title != "" {
		b.WriteString(f.title + "\n\n")
	}
	for ri, row := range r.rows {
		if ri > 0 {
			b.WriteByte('\n')
		}
		for i, c := range r.cols {
			b.WriteString(c.name + o.sep + value(row[i]) + "\n")
		}
	}
	if len(f.footers) > 0 && len(r.rows) > 0 {
		b.WriteString("\n" + strings.Join(f.footers, "\n") + "\n")
	}
}
