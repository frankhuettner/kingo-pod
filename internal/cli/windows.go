package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/frankhuettner/kingo-pod/v2/internal/keys"
)

// What kingo-pod asks Windows from Ubuntu, under WSL: where Windows'
// Downloads folder is (part 7m, downloads.go), and whether BitLocker
// encrypts the drive with Ubuntu's disk (part 7p).

// Windows' programs as Ubuntu sees them: by their full path, for WSL puts
// Windows' folders on the PATH only with appendWindowsPath, which is often
// off. System32 is below /mnt/c, unless /etc/wsl.conf mounts Windows'
// drives elsewhere (automount root); then wslpath says where.
const (
	system32      = "/mnt/c/Windows/System32"
	cmdExe        = "cmd.exe"
	powershellExe = "WindowsPowerShell/v1.0/powershell.exe"
)

// winProgram is the program prog of System32 (cmdExe, powershellExe) as
// Ubuntu sees it.
func (a *App) winProgram(ctx context.Context, prog string) string {
	a.sys32Once.Do(func() {
		a.sys32 = system32
		if isDir(system32) || a.Output == nil {
			return
		}
		out, err := a.Output(ctx, "wslpath", "-u", `C:\Windows\System32`)
		if d := strings.TrimSpace(string(out)); err == nil && filepath.IsAbs(d) && isDir(d) {
			a.sys32 = d
		}
	})
	return filepath.Join(a.sys32, prog)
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

// bitLockerScript prints "bitlocker C: 1": the drive with Ubuntu's disk
// (ext4.vhdx, and in it the keys file), and the shell's property
// System.Volume.BitLockerProtection of it, which Explorer shows and which
// any user may read; manage-bde and Get-BitLockerVolume need an admin.
// The drive is that of the folder that WSL keeps for this Ubuntu: BasePath
// in WSL's key of the registry, next to its DistributionName (WSL's source,
// LxssUserSession.cpp, writes it there, also for wsl --manage --move).
// Without such an entry, it is the drive of %LOCALAPPDATA%, where WSL puts
// a new Ubuntu. BasePath may begin with \\?\. KINGO_DISTRO is the name of
// this Ubuntu ($WSL_DISTRO_NAME), checked by bitLockerFor. When something
// fails on the way, it prints "bitlocker-error".
const bitLockerScript = `$ErrorActionPreference = 'Stop'
try {
  $n = 'KINGO_DISTRO'
  $p = $null
  if ($n) {
    foreach ($k in Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction SilentlyContinue) {
      $e = Get-ItemProperty -LiteralPath $k.PSPath
      if ($e.DistributionName -eq $n) { $p = $e.BasePath }
    }
  }
  if (-not $p) { $p = $env:LOCALAPPDATA }
  if ($p -match '^(\\\\\?\\)?([A-Za-z]:)') { $d = $Matches[2] } else { throw 'no drive' }
  $f = (New-Object -ComObject Shell.Application).NameSpace($d + '\')
  if (-not $f) { throw 'no folder' }
  "bitlocker $d " + $f.Self.ExtendedProperty('System.Volume.BitLockerProtection')
} catch { 'bitlocker-error' }`

// distroName is how WSL names an Ubuntu: letters, digits, ".", "_", "-".
var distroName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// bitLockerFor is bitLockerScript for the Ubuntu named distro: a name WSL
// would not give, "" included, goes in as "", and Windows looks at
// %LOCALAPPDATA%'s drive.
func bitLockerFor(distro string) string {
	if !distroName.MatchString(distro) {
		distro = ""
	}
	return strings.Replace(bitLockerScript, "KINGO_DISTRO", distro, 1)
}

// diskCheck is the check of the disk's encryption on this laptop:
// Windows' BitLocker under WSL, else keys.DiskEncrypted (FileVault on a
// Mac).
func (a *App) diskCheck() func(context.Context) keys.Disk {
	if a.WSL {
		return a.bitLocker
	}
	return keys.DiskEncrypted
}

// bitLockerWait is how long PowerShell may take: it needs a few seconds to
// start, more on a slow laptop.
const bitLockerWait = 10 * time.Second

// bitLocker is App.DiskEncrypted under WSL: what Windows says about the
// encryption of the drive with Ubuntu's disk; unknown when Windows does not
// answer (no interop, a Windows that forbids PowerShell's COM objects, 10 s
// gone).
func (a *App) bitLocker(ctx context.Context) keys.Disk {
	if a.Output == nil {
		return keys.Disk{}
	}
	ctx, cancel := context.WithTimeout(ctx, bitLockerWait)
	defer cancel()
	// -OutputFormat Text: called from another PowerShell, it would answer
	// in XML
	out, err := a.Output(ctx, a.winProgram(ctx, powershellExe), "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text",
		"-EncodedCommand", encodedCommand(bitLockerFor(a.Getenv("WSL_DISTRO_NAME"))))
	if err != nil {
		a.Log.Info("bitlocker", "err", err)
		return keys.Disk{}
	}
	text := windowsText(out)
	a.Log.Info("bitlocker", "answer", strings.TrimSpace(text))
	return bitLockerState(text)
}

// What to do in Windows, by BitLocker's state (Microsoft: "Device
// Encryption in Windows", support.microsoft.com/help/4502379, and "Suspend
// BitLocker protection for non-Microsoft software updates", Learn; checked
// 6 Dec 2026).
const (
	turnOnBitLocker = "Turn it on in Windows: Settings → Privacy & security → Device encryption. " +
		"On Windows Pro, if that page is not there: Control Panel → System and Security → BitLocker Drive Encryption → Turn on BitLocker. " +
		"If neither is there, keep your laptop with you."
	resumeBitLocker = "Restart Windows: an update may suspend BitLocker until the next start. " +
		"If it stays suspended: Control Panel → System and Security → BitLocker Drive Encryption → Resume protection."
	activateBitLocker = "On Windows Home, sign in to Windows once with a Microsoft account: that finishes it. " +
		"On Windows Pro: Control Panel → System and Security → BitLocker Drive Encryption → Turn on BitLocker."
	encryptingBitLocker = "Leave your laptop on until Windows is done. " +
		"If Windows paused it, go on in Control Panel → System and Security → BitLocker Drive Encryption."
	cannotBitLocker = "Keep your laptop with you."
)

// bitLockerState reads the line of bitLockerScript. The values of
// System.Volume.BitLockerProtection are Windows' own (the property's
// schema in propsys.dll: On 1, Off 2, Encrypting 3, Decrypting 4,
// Suspended 5, Locked 6, OffNoTurnOn 7, OnPreProvisioned 8), and what
// Explorer shows for them was checked against manage-bde on Windows 10
// (Stack Overflow, question 23841973, answers 64328877 and 79744708).
// Suspended and "waiting for activation" (8) encrypt the disk, but keep
// its key open on it: whoever has the laptop reads it. 3 is an encryption
// that runs or that Windows paused: part of the disk is not encrypted yet.
// 7 is off, and Windows cannot turn it on (no source says more than its
// name): telling how to turn it on would send the student in circles. No
// value at all may be a drive that another program encrypts, and an error
// says nothing either.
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
		open := func(problem, advice string) keys.Disk {
			return keys.Disk{Known: true, Problem: fmt.Sprintf(problem, drive) + keys.AnyoneReads, Advice: advice}
		}
		switch value {
		case "1", "6":
			return keys.Disk{Known: true, Encrypted: true}
		case "2", "4":
			return keys.NotEncrypted(turnOnBitLocker)
		case "3":
			return keys.Disk{Known: true, Problem: fmt.Sprintf("Windows is still encrypting drive %s, so part of it is not encrypted yet", drive), Advice: encryptingBitLocker}
		case "5":
			return open("BitLocker is suspended on drive %s, so the key to the disk lies open on it", resumeBitLocker)
		case "7":
			return open("Drive %s is not encrypted, and Windows cannot encrypt it", cannotBitLocker)
		case "8":
			return open("The encryption of drive %s waits for activation, so the key to the disk lies open on it", activateBitLocker)
		}
		return keys.Disk{}
	}
	return keys.Disk{}
}
