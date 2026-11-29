// Package logx writes kingo's log to ~/.local/state/kingo/kingo.log.
//
// The log is for "kingo status --all" and for the teacher. Callers log
// command names and results, never arguments or keys.
package logx

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// MaxSize is the size at which the log moves to kingo.log.1.
const MaxSize = 1 << 20

// Open opens the log for appending. If that fails, kingo still runs: the
// logger then writes nowhere.
func Open(path string) (*slog.Logger, func() error) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return discard, func() error { return nil }
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > MaxSize {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return discard, func() error { return nil }
	}
	return slog.New(slog.NewTextHandler(f, nil)), f.Close
}
