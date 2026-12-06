package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// Windows' programs under WSL: kingo-pod runs in Ubuntu, and asks Windows
// where its Downloads folder is (part 7m, downloads.go) and whether
// BitLocker encrypts the drive with Ubuntu's disk (part 7p, disk.go); the
// Explorer shows folders and pages (spawn.go).

// Windows' programs, as paths below C:\Windows. kingo-pod starts them by
// their full path: WSL puts Windows' folders on the PATH only with
// appendWindowsPath, which is often off.
const (
	winCmd        = "System32/cmd.exe"
	winPowerShell = "System32/WindowsPowerShell/v1.0/powershell.exe"
	winExplorer   = "explorer.exe"
)

// mntWindows is C:\Windows where WSL mounts it, unless /etc/wsl.conf
// names another automount root.
var mntWindows = "/mnt/c/Windows"

// winDir is C:\Windows as Ubuntu sees it, found at its first use:
// mntWindows, else where wslpath says; "" outside WSL, and when neither
// is there. A test sets App.WinDir.
func (a *App) winDir(ctx context.Context) string {
	if !a.WSL {
		return ""
	}
	a.winDirOnce.Do(func() {
		switch {
		case a.WinDir != "":
		case isDir(mntWindows):
			a.WinDir = mntWindows
		case a.Output != nil:
			out, err := a.Output(ctx, "wslpath", "-u", `C:\Windows`)
			if d := strings.TrimSpace(string(out)); err == nil && filepath.IsAbs(d) && isDir(d) {
				a.WinDir = d
			}
		}
	})
	return a.WinDir
}

// windowsDrive is Windows' drive C: as Ubuntu sees it, the drive of
// winDir; "" outside WSL.
func (a *App) windowsDrive(ctx context.Context) string {
	if d := a.winDir(ctx); d != "" {
		return filepath.Dir(d)
	}
	return ""
}

// winProgram is Windows' program prog (winCmd …) as Ubuntu sees it; ""
// when Windows is not there.
func (a *App) winProgram(ctx context.Context, prog string) string {
	if d := a.winDir(ctx); d != "" {
		return filepath.Join(d, prog)
	}
	return ""
}

// errNoWindows: kingo-pod runs outside WSL, or cannot find Windows.
var errNoWindows = errors.New("no Windows here")

// windows runs Windows' program prog with args, waits for it, and returns
// what it wrote, as text.
func (a *App) windows(ctx context.Context, prog string, args ...string) (string, error) {
	path := a.winProgram(ctx, prog)
	if path == "" || a.Output == nil {
		return "", errNoWindows
	}
	out, err := a.Output(ctx, path, args...)
	return windowsText(out), err
}

// windowsText is what a program of Windows wrote: in UTF-16
// (little-endian, as cmd.exe /u writes); without a 0 byte it is plain
// text already. A byte-order mark goes, of UTF-16 or of UTF-8.
func windowsText(b []byte) string {
	s := string(b)
	if bytes.IndexByte(b, 0) >= 0 {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		s = string(utf16.Decode(u))
	}
	return strings.TrimPrefix(s, "\uFEFF")
}

// utf16le is s in UTF-16 (little-endian), as Windows writes it.
func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// encodedCommand is script as powershell.exe -EncodedCommand takes it:
// Base64 of UTF-16 (little-endian). So no quote of the script meets the
// quoting of Windows' command line on its way from Ubuntu.
func encodedCommand(script string) string {
	return base64.StdEncoding.EncodeToString(utf16le(script))
}
