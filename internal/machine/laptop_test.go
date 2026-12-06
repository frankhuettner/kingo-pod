package machine

import (
	"context"
	"runtime"
	"testing"
)

// vm_stat on Frank's Mac, 30 Nov 2026 (macOS 27.2.1, 36 GB)
const vmStat = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                    33721.
Pages active:                                 543074.
Pages inactive:                               566693.
Pages speculative:                               209.
Pages throttled:                                   0.
Pages wired down:                             352253.
Pages purgeable:                               36323.
"Translation faults":                     6133946700.
Pages copy-on-write:                       175666949.
File-backed pages:                            365786.
Anonymous pages:                              744190.
Pages stored in compressor:                  1794522.
Pages occupied by compressor:                 808016.
`

func TestMacUsed(t *testing.T) {
	want := uint64(744190-36323+352253+808016) * 16384
	if got := macUsed(vmStat); got != want {
		t.Errorf("macUsed = %d, want %d", got, want)
	}
	if got := macUsed("nothing"); got != 0 {
		t.Errorf("no vm_stat: %d", got)
	}
}

func TestMemInfo(t *testing.T) {
	total, used := memInfo("MemTotal:        8029124 kB\nMemFree:          512000 kB\nMemAvailable:    5029124 kB\n")
	if total != 8029124<<10 || used != 3000000<<10 {
		t.Errorf("%d %d", total, used)
	}
	if total, used := memInfo("MemTotal: 100 kB\n"); total != 100<<10 || used != 0 {
		t.Errorf("without MemAvailable: %d %d", total, used)
	}
}

func TestOsRelease(t *testing.T) {
	data := "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nID=ubuntu\n"
	if got := osRelease(data); got != "Ubuntu 24.04.1 LTS" {
		t.Errorf("%q", got)
	}
	if got := osRelease("NAME='Alpine Linux'\nVERSION_ID=3.20.1\n"); got != "Alpine Linux 3.20.1" {
		t.Errorf("%q", got)
	}
}

func TestCPUModel(t *testing.T) {
	data := "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Intel(R) Core(TM)  i7-1185G7 @ 3.00GHz\n"
	if got := cpuModel(data); got != "Intel(R) Core(TM) i7-1185G7 @ 3.00GHz" {
		t.Errorf("%q", got)
	}
	if got := cpuModel("processor\t: 0\nBogoMIPS\t: 50.00\n"); got != "" {
		t.Errorf("ARM: %q", got)
	}
}

// Read on the laptop the test runs on: the parts every laptop has.
func TestRead(t *testing.T) {
	in := Read(context.Background(), runtime.GOOS, false, t.TempDir(), "")
	if in.Kind == "" || in.Cores < 1 || in.DiskTotal == 0 || in.DiskFree > in.DiskTotal {
		t.Errorf("%+v", in)
	}
	if in.MemTotal == 0 || in.MemUsed > in.MemTotal {
		t.Errorf("memory: %+v", in)
	}
	t.Logf("%+v", in)
}
