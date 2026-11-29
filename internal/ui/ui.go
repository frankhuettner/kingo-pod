// Package ui holds what kingo needs to talk to people: whether there is a
// terminal at all. Without one (a workbook script, a pipe), menus are not
// shown; kingo prints only the list (Skizze, Runde 29).
package ui

import (
	"io"
	"os"

	"golang.org/x/term"
)

// IsTerminal reports whether w is a terminal a person types in.
func IsTerminal(w any) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Interactive reports whether kingo may ask questions: both input and
// output must be a terminal.
func Interactive(in io.Reader, out io.Writer) bool {
	return IsTerminal(in) && IsTerminal(out)
}
