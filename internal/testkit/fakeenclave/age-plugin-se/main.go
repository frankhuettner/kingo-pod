// Command age-plugin-se is kingo-pod's stand-in for the real one in tests
// (internal/testkit/fakeenclave): go build -o <dir>/age-plugin-se .
package main

import (
	"os"

	"github.com/frankhuettner/kingo-pod/v2/internal/testkit/fakeenclave"
)

func main() { os.Exit(fakeenclave.Main()) }
