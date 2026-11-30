// Package block keeps kingo's lines in a file that belongs to someone else
// (a project's .gitignore, the student's .zshrc): between a start mark and
// an end mark, and nothing else in the file changes. A mark without its
// partner is an error: kingo does not guess where its lines end (kingo 1.4,
// shortcuts_whole).
package block

import (
	"fmt"
	"strings"
)

// Set returns text with kingo's block holding body (whole lines, the marks
// not included): the old block replaced, or a new one at the end, after a
// blank line. An empty body takes the block out, and the blank line before
// it.
func Set(text, start, end, body string) (string, error) {
	lines := strings.SplitAfter(text, "\n")
	from, to, err := find(lines, start, end)
	if err != nil {
		return "", err
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	whole := ""
	if body != "" {
		whole = start + "\n" + body + end + "\n"
	}
	if from < 0 {
		if whole == "" {
			return text, nil
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if text != "" && !strings.HasSuffix(text, "\n\n") {
			text += "\n"
		}
		return text + whole, nil
	}
	before := strings.Join(lines[:from], "")
	after := strings.Join(lines[to+1:], "")
	if whole == "" && strings.HasSuffix(before, "\n\n") {
		before = before[:len(before)-1]
	}
	return before + whole + after, nil
}

// Get returns the lines between the marks, and whether the block is there.
func Get(text, start, end string) (string, bool, error) {
	lines := strings.SplitAfter(text, "\n")
	from, to, err := find(lines, start, end)
	if err != nil || from < 0 {
		return "", false, err
	}
	return strings.Join(lines[from+1:to], ""), true, nil
}

// find is the line of each mark, -1 for none.
func find(lines []string, start, end string) (int, int, error) {
	from, to := -1, -1
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case start:
			if from >= 0 {
				return 0, 0, fmt.Errorf("it has %q twice", start)
			}
			from = i
		case end:
			if to >= 0 {
				return 0, 0, fmt.Errorf("it has %q twice", end)
			}
			to = i
		}
	}
	switch {
	case from < 0 && to < 0:
		return -1, -1, nil
	case from < 0 || to < 0 || to < from:
		return 0, 0, fmt.Errorf("it has %q without %q after it", start, end)
	}
	return from, to, nil
}
