package cli

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Whether the disk with the keys file is encrypted (part 7p): FileVault on
// a Mac, BitLocker under WSL. kp keys add and kp doctor warn when it is
// not.

// diskState is what kingo-pod can tell about the disk's encryption.
type diskState struct {
	known   bool   // false: kingo-pod cannot tell, and says nothing
	problem string // what is wrong, in whole sentences; "": nothing
	advice  string // what to do about it, in whole sentences
}

// encrypted reports whether the disk is known to be encrypted.
func (d diskState) encrypted() bool { return d.known && d.problem == "" }

// notEncrypted says what a disk without encryption means for the keys.
const notEncrypted = "Your disk is not encrypted. " + anyoneReads

// anyoneReads is what an open disk means for the keys.
const anyoneReads = "Anyone who has your laptop can read your keys."

// diskCheck is the check of the disk's encryption on this laptop.
func (a *App) diskCheck() func(context.Context) diskState {
	switch {
	case a.WSL:
		return a.bitLocker
	case a.GOOS == "darwin":
		return a.fileVault
	}
	return func(context.Context) diskState { return diskState{} } // Linux cannot tell
}

// diskOnce holds the answer of App.DiskEncrypted for this run.
type diskOnce struct {
	mu     sync.Mutex
	done   bool
	answer diskState
}

// disk is the answer of App.DiskEncrypted, asked once per run, so that
// saving several keys starts PowerShell once; an attempt that its caller
// cancelled is not kept.
func (a *App) disk(ctx context.Context) diskState {
	a.diskOnce.mu.Lock()
	defer a.diskOnce.mu.Unlock()
	if a.diskOnce.done {
		return a.diskOnce.answer
	}
	d := a.DiskEncrypted(ctx)
	if ctx.Err() == nil {
		a.diskOnce.done, a.diskOnce.answer = true, d
	}
	return d
}

// diskNote warns once per change of keys when the disk d is not encrypted.
func (a *App) diskNote(d diskState) {
	if d.problem != "" {
		fmt.Fprintf(a.Out, "! %s\n  %s\n", d.problem, d.advice)
	}
}

// fileVault says whether FileVault is on, within 3 s. `fdesetup status`
// needs no admin and prints "FileVault is On." or "FileVault is Off."
// (Skizze, after Runde 18: checked on Frank's Mac, 29 Nov 2026).
func (a *App) fileVault(ctx context.Context) diskState {
	if a.Output == nil {
		return diskState{}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := a.Output(ctx, "/usr/bin/fdesetup", "status")
	switch s := string(out); {
	case err != nil:
	case strings.Contains(s, "FileVault is On"):
		return diskState{known: true}
	case strings.Contains(s, "FileVault is Off"):
		return diskState{known: true, problem: notEncrypted,
			advice: "Turn on FileVault: System Settings → Privacy & Security → FileVault."}
	}
	return diskState{}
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

// distroOK reports whether distro is a name WSL gives an Ubuntu: letters,
// digits, ".", "_", "-".
func distroOK(distro string) bool {
	if len(distro) == 0 || len(distro) > 64 {
		return false
	}
	for i := range len(distro) {
		switch c := distro[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// bitLockerFor is bitLockerScript for the Ubuntu named distro: a name WSL
// would not give, "" included, goes in as "", and Windows looks at
// %LOCALAPPDATA%'s drive.
func bitLockerFor(distro string) string {
	if !distroOK(distro) {
		distro = ""
	}
	return strings.Replace(bitLockerScript, "KINGO_DISTRO", distro, 1)
}

// bitLockerWait is how long PowerShell may take: it needs a few seconds to
// start, more on a slow laptop.
const bitLockerWait = 10 * time.Second

// bitLocker is what Windows says about the encryption of the drive with
// Ubuntu's disk, within bitLockerWait; unknown when Windows does not answer
// (no interop, a Windows that forbids PowerShell's COM objects, the time is
// up).
func (a *App) bitLocker(ctx context.Context) diskState {
	ctx, cancel := context.WithTimeout(ctx, bitLockerWait)
	defer cancel()
	// -OutputFormat Text: called from another PowerShell, it would answer
	// in XML
	text, err := a.windows(ctx, winPowerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-OutputFormat", "Text",
		"-EncodedCommand", encodedCommand(bitLockerFor(a.Getenv("WSL_DISTRO_NAME"))))
	if err != nil {
		a.Log.Info("bitlocker", "err", err)
		return diskState{}
	}
	a.Log.Info("bitlocker", "answer", strings.TrimSpace(text))
	return bitLockerState(text)
}

// bitLockerPanel is where Windows Pro turns BitLocker on and off.
const bitLockerPanel = "Control Panel → System and Security → BitLocker Drive Encryption"

// bitLockerState reads the line of bitLockerScript. The values of
// System.Volume.BitLockerProtection are Windows' own (the property's
// schema in propsys.dll: On 1, Off 2, Encrypting 3, Decrypting 4,
// Suspended 5, Locked 6, OffNoTurnOn 7, OnPreProvisioned 8), and what
// Explorer shows for them was checked against manage-bde on Windows 10
// (Stack Overflow, question 23841973, answers 64328877 and 79744708). What
// to do is from Microsoft ("Device Encryption in Windows",
// support.microsoft.com/help/4502379; "Suspend BitLocker protection for
// non-Microsoft software updates", Learn; checked 6 Dec 2026). No value at
// all may be a drive that another program encrypts, and an error says
// nothing either.
func bitLockerState(out string) diskState {
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "bitlocker" {
			continue
		}
		drive, value := f[1], ""
		if len(f) > 2 {
			value = f[2]
		}
		var problem, advice string
		switch value {
		case "1", "6": // on; locked
		case "2", "4": // off; decrypting
			problem = notEncrypted
			advice = "Turn it on in Windows: Settings → Privacy & security → Device encryption. " +
				"On Windows Pro, if that page is not there: " + bitLockerPanel + " → Turn on BitLocker. " +
				"If neither is there, keep your laptop with you."
		case "3": // an encryption that runs, or that Windows paused: no alarm
			problem = fmt.Sprintf("Windows is still encrypting drive %s, so part of it is not encrypted yet.", drive)
			advice = "Leave your laptop on until Windows is done. If Windows paused it, go on in " + bitLockerPanel + "."
		case "5": // encrypted, but the key lies open on the disk
			problem = fmt.Sprintf("BitLocker is suspended on drive %s, so the key to the disk lies open on it. %s", drive, anyoneReads)
			advice = "Restart Windows: an update may suspend BitLocker until the next start. " +
				"If it stays suspended: " + bitLockerPanel + " → Resume protection."
		case "7": // off, and Windows cannot turn it on (no source says more than
			// its name): how to turn it on would send the student in circles
			problem = fmt.Sprintf("Drive %s is not encrypted, and Windows cannot encrypt it. %s", drive, anyoneReads)
			advice = "Keep your laptop with you."
		case "8": // "waiting for activation": encrypted, the key open on the disk
			problem = fmt.Sprintf("The encryption of drive %s waits for activation, so the key to the disk lies open on it. %s", drive, anyoneReads)
			advice = "On Windows Home, sign in to Windows once with a Microsoft account: that finishes it. " +
				"On Windows Pro: " + bitLockerPanel + " → Turn on BitLocker."
		default:
			return diskState{}
		}
		return diskState{known: true, problem: problem, advice: advice}
	}
	return diskState{}
}
