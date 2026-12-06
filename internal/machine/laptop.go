// Package machine reads what `kingo status` says about the laptop: the
// system, the memory and the storage (Skizze, Runde 32). Each part that
// cannot be read stays empty; status then leaves its line out.
package machine

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Info is what kingo knows about this laptop.
type Info struct {
	Kind      string // "Mac", "Windows" (Linux in WSL), "Linux"
	System    string // "macOS 27.2.1", "Ubuntu 24.04.1 LTS"
	Chip      string // "Apple M3 Max"
	Cores     int
	MemTotal  uint64 // bytes; 0: unknown
	MemUsed   uint64
	DiskTotal uint64 // the disk of the home folder
	DiskFree  uint64 // what the user may still write
	// DiskWindows: under WSL, the numbers are those of drive C: of
	// Windows, which is fuller than Linux's own disk
	DiskWindows bool
}

// Read reads the laptop. It runs a few small programs of the system on a
// Mac (sw_vers, sysctl, vm_stat), each with a short time limit. Under WSL,
// drive is Windows' C: as Ubuntu sees it (/mnt/c), or "".
func Read(ctx context.Context, goos string, wsl bool, home, drive string) Info {
	in := Info{Cores: runtime.NumCPU()}
	switch goos {
	case "darwin":
		in.Kind = "Mac"
		if v := run(ctx, "/usr/bin/sw_vers", "-productVersion"); v != "" {
			in.System = "macOS " + v
		}
		lines := strings.Split(run(ctx, "/usr/sbin/sysctl", "-n", "machdep.cpu.brand_string", "hw.memsize"), "\n")
		if len(lines) == 2 {
			in.Chip = strings.TrimSpace(lines[0])
			in.MemTotal, _ = strconv.ParseUint(strings.TrimSpace(lines[1]), 10, 64)
		}
		in.MemUsed = macUsed(run(ctx, "/usr/bin/vm_stat"))
	default:
		in.Kind = "Linux"
		if wsl {
			in.Kind = "Windows"
		}
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			in.System = osRelease(string(data))
		}
		if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
			in.Chip = cpuModel(string(data))
		}
		if data, err := os.ReadFile("/proc/meminfo"); err == nil {
			in.MemTotal, in.MemUsed = memInfo(string(data))
		}
	}
	if total, free, ok := space(home); ok && home != "" {
		in.DiskTotal, in.DiskFree = total, free
	}
	// Under WSL 2, Linux lives in a virtual disk on the Windows drive that
	// grows as files come (up to 1 TB by default; Microsoft Learn, "How to
	// manage WSL disk space"). Its own numbers then say nearly nothing of
	// the room left on C:, so the smaller free room counts.
	if wsl && drive != "" {
		if total, free, ok := space(drive); ok && free < in.DiskFree {
			in.DiskTotal, in.DiskFree, in.DiskWindows = total, free, true
		}
	}
	return in
}

func run(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var (
	pageSize = regexp.MustCompile(`page size of (\d+) bytes`)
	vmLine   = regexp.MustCompile(`(?m)^"?([^:"]+)"?:\s+(\d+)\.?$`)
)

// macUsed is the memory in use as Activity Monitor counts it ("Memory
// Used" = app memory + wired + compressed), from the output of vm_stat.
func macUsed(vmStat string) uint64 {
	m := pageSize.FindStringSubmatch(vmStat)
	if m == nil {
		return 0
	}
	size, _ := strconv.ParseUint(m[1], 10, 64)
	pages := map[string]uint64{}
	for _, l := range vmLine.FindAllStringSubmatch(vmStat, -1) {
		pages[l[1]], _ = strconv.ParseUint(l[2], 10, 64)
	}
	app := pages["Anonymous pages"]
	if p := pages["Pages purgeable"]; app > p {
		app -= p
	}
	if app == 0 {
		app = pages["Pages active"] // macOS before 11 had no "Anonymous pages"
	}
	return (app + pages["Pages wired down"] + pages["Pages occupied by compressor"]) * size
}

// osRelease is the name of the Linux, from /etc/os-release.
func osRelease(data string) string {
	fields := map[string]string{}
	for _, l := range strings.Split(data, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			if u, err := strconv.Unquote(v); err == nil {
				v = u
			}
			fields[k] = strings.Trim(v, `'`)
		}
	}
	if v := fields["PRETTY_NAME"]; v != "" {
		return v
	}
	return strings.TrimSpace(fields["NAME"] + " " + fields["VERSION_ID"])
}

// cpuModel is the processor's name from /proc/cpuinfo; an ARM Linux
// names none there.
func cpuModel(data string) string {
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.Join(strings.Fields(v), " ")
		}
	}
	return ""
}

// memInfo is the memory and what of it is in use, from /proc/meminfo: in
// use is what the kernel would not give to a new program (MemAvailable).
// Under WSL this is the memory Windows gives to Linux.
func memInfo(data string) (total, used uint64) {
	kb := map[string]uint64{}
	for _, l := range strings.Split(data, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				n, _ := strconv.ParseUint(f[0], 10, 64)
				kb[k] = n << 10
			}
		}
	}
	total = kb["MemTotal"]
	if avail := kb["MemAvailable"]; avail > 0 && avail <= total {
		used = total - avail
	}
	return total, used
}
