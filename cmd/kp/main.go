// kingo brings a coding agent, and a course, onto a student's laptop.
// See README.md on the branch feature/kingo-2.0 of kingo-pod.
package main

import (
	"os"
	"path/filepath"

	"github.com/frankhuettner/kingo-pod/v2/internal/cli"
	"github.com/frankhuettner/kingo-pod/v2/internal/psql"
)

func main() {
	// under the name psql, kp is kingo-pod's small psql and nothing else:
	// the agents' tools folder links bin/psql to kp (part 7k)
	if filepath.Base(os.Args[0]) == "psql" {
		os.Exit(psql.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(cli.Main())
}
