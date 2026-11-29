package keys

import (
	"context"
	"os/exec"
	"strings"
)

// DiskEncrypted reports whether FileVault is on. `fdesetup status` needs no
// admin and prints "FileVault is On." or "FileVault is Off." (Skizze, after
// Runde 18: checked on Frank's Mac, 29 Nov 2026).
// known is false when kingo cannot tell.
func DiskEncrypted(ctx context.Context) (encrypted, known bool) {
	out, err := exec.CommandContext(ctx, "/usr/bin/fdesetup", "status").Output()
	if err != nil {
		return false, false
	}
	s := string(out)
	switch {
	case strings.Contains(s, "FileVault is On"):
		return true, true
	case strings.Contains(s, "FileVault is Off"):
		return false, true
	}
	return false, false
}

// DiskAdvice says how to turn encryption on.
const DiskAdvice = "Turn on FileVault: System Settings → Privacy & Security → FileVault."
