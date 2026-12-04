// kingo brings a coding agent, and a course, onto a student's laptop.
// See README.md on the branch feature/kingo-2.0 of kingo-pod.
package main

import (
	"os"

	"github.com/frankhuettner/kingo-pod/v2/internal/cli"
)

func main() {
	os.Exit(cli.Main())
}
