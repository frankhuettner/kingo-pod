package browser

import (
	"slices"
	"testing"
)

func TestMissing(t *testing.T) {
	ldd := `	linux-vdso.so.1 (0x00007ffd)
	libdl.so.2 => /lib/x86_64-linux-gnu/libdl.so.2 (0x00007f)
	libglib-2.0.so.0 => not found
	libgobject-2.0.so.0 => not found
	libnss3.so => not found
	libasound.so.2 => not found
	libsomethingelse.so.9 => not found
`
	// Ubuntu 24.04 knows the t64 names; an older one does not
	got := missing(ldd, func(n string) bool { return n != "libglib2.0-0t64" }, func(string) bool { return true })
	want := []string{"libglib2.0-0", "libnss3", "libasound2t64"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := missing("", func(string) bool { return true }, func(string) bool { return false }); !slices.Equal(got, []string{"fonts-liberation", "fonts-noto-cjk"}) {
		t.Errorf("fonts: %v", got)
	}
	// a library with one name asks apt-cache nothing, and each name is asked once
	var asked []string
	missing(ldd, func(n string) bool { asked = append(asked, n); return true }, func(string) bool { return true })
	if !slices.Equal(asked, []string{"libglib2.0-0t64", "libasound2t64"}) {
		t.Errorf("asked %v", asked)
	}
	if InstallLine([]string{"a", "b"}) != "sudo apt-get install -y a b" {
		t.Error(InstallLine([]string{"a", "b"}))
	}
}
