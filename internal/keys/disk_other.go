//go:build !darwin

package keys

import "context"

// DiskEncrypted cannot tell yet on Linux and WSL. How to see BitLocker from
// WSL without admin is still to be checked (Skizze, step 2, "zu prüfen").
func DiskEncrypted(ctx context.Context) (encrypted, known bool) {
	return false, false
}

// DiskAdvice says how to turn encryption on.
const DiskAdvice = "Turn on disk encryption (BitLocker on Windows)."
