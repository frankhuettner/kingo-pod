//go:build !darwin

package keys

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

// HostID names this computer: the SHA-256 of /etc/machine-id. Linux has
// no Secure Enclave; only the tests seal keys here, with a stand-in for
// age-plugin-se.
func HostID(context.Context) string {
	data, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return ""
	}
	h := sha256.Sum256([]byte(strings.TrimSpace(string(data))))
	return hex.EncodeToString(h[:8])
}

// EnclaveOS: no Secure Enclave outside a Mac.
func EnclaveOS() bool { return false }
