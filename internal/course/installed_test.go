package course

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	if c, err := Installed(dir, "abp-fmba-2027"); c != nil || err != nil {
		t.Errorf("none: %v %v", c, err)
	}
	put := func(name, v string) {
		at := filepath.Join(dir, "abp-fmba-2027", name)
		os.MkdirAll(at, 0o755)
		os.WriteFile(filepath.Join(at, SpecFile), []byte(strings.Replace(good, `"1.2.0"`, `"`+v+`"`, 1)), 0o644)
	}
	put("1.9.0", "1.9.0")
	put("1.10.0", "1.10.0")
	put("1.2.0", "1.2.0")
	put(".2.0.0-x7", "2.0.0") // being filled
	os.WriteFile(filepath.Join(dir, "abp-fmba-2027", "3.0.0"), []byte("x"), 0o644)
	c, err := Installed(dir, "abp-fmba-2027")
	if err != nil || c.Spec.Version != "1.10.0" || c.Dir != filepath.Join(dir, "abp-fmba-2027", "1.10.0") || c.Name != "abp-fmba-2027" {
		t.Fatalf("%+v %v", c, err)
	}
	put("1.11.0", "1.10.0")
	if _, err := Installed(dir, "abp-fmba-2027"); err == nil || !strings.Contains(err.Error(), "holds version 1.10.0") {
		t.Errorf("%v", err)
	}
}
