//go:build !darwin

package keys

import "context"

// DiskEncrypted cannot tell on Linux. Under WSL, kingo-pod asks Windows
// about BitLocker instead (internal/cli/windows.go, part 7p).
func DiskEncrypted(context.Context) Disk { return Disk{} }
