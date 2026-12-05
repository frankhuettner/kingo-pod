package keys

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var platformUUID = regexp.MustCompile(`"IOPlatformUUID" = "([^"]+)"`)

// HostID names this Mac: the SHA-256 of its hardware UUID, which needs no
// admin to read. A Seal remembers it, so that kingo-pod can say "another
// Mac" instead of an error of CryptoKit, when the keys came with Migration
// Assistant or a backup onto a new Mac. "" when it cannot tell.
func HostID(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return ""
	}
	m := platformUUID.FindSubmatch(out)
	if m == nil {
		return ""
	}
	h := sha256.Sum256(m[1])
	return hex.EncodeToString(h[:8])
}

// EnclaveOS reports whether this macOS can make keys in the Secure
// Enclave for age-plugin-se: macOS 14 or newer. Whether the Mac has a
// Secure Enclave, only age-plugin-se keygen tells.
func EnclaveOS() bool {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return false
	}
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n >= 14
}
