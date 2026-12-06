package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// What kingo-pod asks Windows from Ubuntu, under WSL: where Windows'
// Downloads folder is (part 7m, downloads.go), and whether BitLocker
// encrypts the drive with Ubuntu's disk (part 7p).

// Windows' programs as Ubuntu sees them: by their full path, for WSL puts
// Windows' folders on the PATH only with appendWindowsPath, which is often
// off.
const (
	system32      = "/mnt/c/Windows/System32"
	cmdExe        = system32 + "/cmd.exe"
	powershellExe = system32 + "/WindowsPowerShell/v1.0/powershell.exe"
)

// windowsText is what a program of Windows wrote: in UTF-16
// (little-endian, as cmd.exe /u writes); without a 0 byte it is plain
// text already.
func windowsText(b []byte) string {
	if bytes.IndexByte(b, 0) < 0 {
		return string(b)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// encodedCommand is script as powershell.exe -EncodedCommand takes it:
// Base64 of UTF-16 (little-endian). So no quote of the script meets the
// quoting of Windows' command line on its way from Ubuntu.
func encodedCommand(script string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// bitLockerScript prints "bitlocker C: 1": the drive of %LOCALAPPDATA% and
// the shell's property System.Volume.BitLockerProtection of it, which
// Explorer shows and which any user may read; manage-bde and
// Get-BitLockerVolume need an admin. WSL keeps Ubuntu's disk (ext4.vhdx,
// and in it the keys file) below %LOCALAPPDATA%, unless the student moved
// it with wsl --manage --move; %SystemDrive% is where Windows is, which
// differs only when the profile lies on another drive, and then the disk
// lies with the profile.
const bitLockerScript = `$d = Split-Path -Qualifier $env:LOCALAPPDATA
$v = (New-Object -ComObject Shell.Application).NameSpace($d).Self.ExtendedProperty('System.Volume.BitLockerProtection')
"bitlocker $d $v"`

// bitLocker is what Windows says about the encryption of the drive with
// Ubuntu's disk; unknown when Windows does not answer (no interop, a
// Windows that forbids PowerShell's COM objects, the caller's time is up).
func (a *App) bitLocker(ctx context.Context) keys.Disk {
	if a.Output == nil {
		return keys.Disk{}
	}
	// -OutputFormat Text: called from another PowerShell, it would answer
	// in XML
	out, err := a.Output(ctx, powershellExe, "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text",
		"-EncodedCommand", encodedCommand(bitLockerScript))
	if err != nil {
		return keys.Disk{}
	}
	return bitLockerState(windowsText(out))
}

// What to do in Windows, by BitLocker's state (Microsoft: "Device
// Encryption in Windows", support.microsoft.com/help/4502379, and "Suspend
// BitLocker protection for non-Microsoft software updates", Learn; checked
// 6 Dec 2026).
const (
	turnOnBitLocker = "Turn it on in Windows: Settings → Privacy & security → Device encryption. " +
		"On Windows Pro, if that page is not there: Control Panel → System and Security → BitLocker Drive Encryption → Turn on BitLocker."
	resumeBitLocker = "Restart Windows: an update may suspend BitLocker until the next start. " +
		"If it stays suspended: Control Panel → System and Security → BitLocker Drive Encryption → Resume protection."
	activateBitLocker = "On Windows Home, sign in to Windows once with a Microsoft account: that finishes it. " +
		"On Windows Pro: Control Panel → System and Security → BitLocker Drive Encryption → Turn on BitLocker."
)

// bitLockerState reads the line of bitLockerScript. The values of
// System.Volume.BitLockerProtection are Windows' own (the property's
// schema in propsys.dll: On 1, Off 2, Encrypting 3, Decrypting 4,
// Suspended 5, Locked 6, OffNoTurnOn 7, OnPreProvisioned 8), and what
// Explorer shows for them was checked against manage-bde on Windows 10
// (Stack Overflow, question 23841973, answers 64328877 and 79744708).
// Suspended and "waiting for activation" (8) encrypt the disk, but keep
// its key open on it: whoever has the laptop reads it. 3 also means a
// paused encryption, which may stay so: kingo-pod says nothing, as for
// no value at all (no BitLocker on this Windows) and any other.
func bitLockerState(out string) keys.Disk {
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "bitlocker" {
			continue
		}
		drive, value := f[1], ""
		if len(f) > 2 {
			value = f[2]
		}
		switch value {
		case "1", "6":
			return keys.Disk{Known: true, Encrypted: true}
		case "2", "4", "7":
			return keys.NotEncrypted(turnOnBitLocker)
		case "5":
			return keys.Disk{Known: true, Advice: resumeBitLocker,
				Problem: fmt.Sprintf("BitLocker is suspended on drive %s, so the key to the disk lies open on it", drive)}
		case "8":
			return keys.Disk{Known: true, Advice: activateBitLocker,
				Problem: fmt.Sprintf("The encryption of drive %s waits for activation, so the key to the disk lies open on it", drive)}
		}
		return keys.Disk{}
	}
	return keys.Disk{}
}
