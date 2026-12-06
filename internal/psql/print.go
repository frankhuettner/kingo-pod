package psql

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
)

// frame is what goes around a table besides its rows: a title above (the
// backslash commands' "List of relations"), and footers below in place of
// psql's "(N rows)" when there are any (\d's "Indexes:").
type frame struct {
	title   string
	footers []string
}

// print writes r as psql does in the format of the options: a command's
// tag, or a table aligned (psql's default), unaligned (-A), as CSV or one
// field per line (-x).
func (s *session) print(r result, f frame) {
	if !r.query {
		if r.tag != "" && !s.o.quiet {
			fmt.Fprintln(s.out, r.tag)
		}
		return
	}
	o := s.o
	if f.footers == nil && o.footer && (!o.expanded || len(r.rows) == 0) {
		f.footers = []string{rowCount(len(r.rows))}
	}
	if o.tuplesOnly {
		f = frame{}
	}
	switch {
	case o.csv:
		printCSV(s.out, r, o)
	case o.expanded && o.unaligned:
		printUnalignedRecords(s.out, r, o)
	case o.expanded:
		printRecords(s.out, r, o, f)
	case o.unaligned:
		printUnaligned(s.out, r, o, f)
	default:
		printAligned(s.out, r, o, f)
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

// printAligned is psql's default: a header centered over each column, a
// rule, the rows with " | " between the columns, numbers on the right, a
// "+" at the end of each line of a value that goes on in the next one, and
// a blank line after the table.
func printAligned(w io.Writer, r result, o options, f frame) {
	n := len(r.cols)
	widths := make([]int, n)
	cells := make([][][]string, len(r.rows)) // row, column, line
	for i, c := range r.cols {
		widths[i] = width(c.name)
	}
	for ri, row := range r.rows {
		cells[ri] = make([][]string, n)
		for i := range n {
			lines := strings.Split(value(row[i]), "\n")
			cells[ri][i] = lines
			for _, l := range lines {
				widths[i] = max(widths[i], width(l))
			}
		}
	}
	total := 3*n - 1
	for _, wd := range widths {
		total += wd
	}
	if f.title != "" {
		if tw := width(f.title); tw >= total {
			fmt.Fprintln(w, f.title)
		} else {
			fmt.Fprintf(w, "%s%s\n", strings.Repeat(" ", (total-tw)/2), f.title)
		}
	}
	var b strings.Builder
	if !o.tuplesOnly {
		b.WriteByte(' ')
		for i, c := range r.cols {
			pad := widths[i] - width(c.name)
			b.WriteString(strings.Repeat(" ", pad/2) + c.name + strings.Repeat(" ", (pad+1)/2))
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
				more := k < len(lines)-1
				pad := strings.Repeat(" ", widths[i]-width(text))
				last := i == n-1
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
	io.WriteString(w, b.String())
}

// printUnaligned is -A: the fields split by -F, one row per line, the
// header first and "(N rows)" last.
func printUnaligned(w io.Writer, r result, o options, f frame) {
	var b strings.Builder
	if f.title != "" {
		b.WriteString(f.title + "\n")
	}
	for _, fields := range lines(r, o) {
		b.WriteString(strings.Join(fields, o.sep) + "\n")
	}
	for _, foot := range f.footers {
		b.WriteString(foot + "\n")
	}
	io.WriteString(w, b.String())
}

// printCSV is --csv: the header (not with -t), then the rows; a field with
// the separator, a quote or a line break goes in quotes.
func printCSV(w io.Writer, r result, o options) {
	sep := ","
	field := func(s string) string {
		if strings.ContainsAny(s, sep+"\"\r\n") {
			return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		}
		return s
	}
	var b strings.Builder
	for _, fields := range lines(r, o) {
		for i, s := range fields {
			fields[i] = field(s)
		}
		b.WriteString(strings.Join(fields, sep) + "\n")
	}
	io.WriteString(w, b.String())
}

// lines are the header (not with -t) and the rows, as text, for -A and
// --csv.
func lines(r result, o options) [][]string {
	var out [][]string
	if !o.tuplesOnly {
		names := make([]string, len(r.cols))
		for i, c := range r.cols {
			names[i] = c.name
		}
		out = append(out, names)
	}
	for _, row := range r.rows {
		fields := make([]string, len(row))
		for i, v := range row {
			fields[i] = value(v)
		}
		out = append(out, fields)
	}
	return out
}

// printRecords is -x: each row as a record, a field per line, as psql's
// print_aligned_vertical does: the values' column at least as wide as the
// record line, a column for "+" when a value goes on in the next line,
// and with -t rules between the records in place of "-[ RECORD n ]".
func printRecords(w io.Writer, r result, o options, f frame) {
	hw, dw, multi := 0, 0, false
	for _, c := range r.cols {
		hw = max(hw, width(c.name))
	}
	for _, row := range r.rows {
		for _, v := range row {
			lines := strings.Split(value(v), "\n")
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
		dw = max(dw, len(strconv.Itoa(len(r.rows)))+12-hw-sw) // "-[ RECORD  ]"
	}
	var b strings.Builder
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
			lines := strings.Split(value(row[i]), "\n")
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
	io.WriteString(w, b.String())
}

// recordLine is psql's line above a record: "-[ RECORD n ]" (n 0: a plain
// rule), with rules to the names' width hw, "+", and to the values' dw
// when those are wider (print_aligned_vertical_line).
func recordLine(n, hw, dw int) string {
	head := "-"
	if n > 0 {
		head += fmt.Sprintf("[ RECORD %d ]", n)
	}
	var b strings.Builder
	b.WriteString(head)
	b.WriteString(strings.Repeat("-", max(hw-len(head), 0)))
	rest := len(head) - hw
	for _, c := range "-+-" {
		if rest--; rest < 0 {
			b.WriteRune(c)
		}
	}
	b.WriteString(strings.Repeat("-", max(dw-max(rest, 0), 0)))
	b.WriteByte('\n')
	return b.String()
}

// printUnalignedRecords is -x with -A: name, separator, value per line, a
// blank line between the records.
func printUnalignedRecords(w io.Writer, r result, o options) {
	var b strings.Builder
	for ri, row := range r.rows {
		if ri > 0 {
			b.WriteByte('\n')
		}
		for i, c := range r.cols {
			b.WriteString(c.name + o.sep + value(row[i]) + "\n")
		}
	}
	io.WriteString(w, b.String())
}
