package keys

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// DiskEncrypted says whether FileVault is on. `fdesetup status` needs no
// admin and prints "FileVault is On." or "FileVault is Off." (Skizze, after
// Runde 18: checked on Frank's Mac, 29 Nov 2026), at once: kingo-pod
// waits 3 s at most.
func DiskEncrypted(ctx context.Context) Disk {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/fdesetup", "status").Output()
	if err != nil {
		return Disk{}
	}
	s := string(out)
	switch {
	case strings.Contains(s, "FileVault is On"):
		return Disk{Known: true, Encrypted: true}
	case strings.Contains(s, "FileVault is Off"):
		return NotEncrypted("Turn on FileVault: System Settings → Privacy & Security → FileVault.")
	}
	return Disk{}
}
