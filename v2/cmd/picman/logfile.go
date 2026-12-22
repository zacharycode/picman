package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"picman"
)

// setupLog sends what the app prints (Go panics and fatal errors, the native
// modules' notes, NSLog) to ~/Library/Logs/Picman/Picman.log. Started from
// Finder, stderr goes nowhere, so a crash left no trace at all. Run from a
// terminal, the output stays there.
//
// A fatal error also aborts instead of exiting (traceback "crash"), so
// macOS writes a crash report too (Console › Crash Reports).
func setupLog() {
	debug.SetTraceback("crash")
	if isTerminal() {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	dir := filepath.Join(home, "Library", "Logs", "Picman")
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	path := filepath.Join(dir, "Picman.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 4<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_ = syscall.Dup2(int(f.Fd()), 1)
	_ = syscall.Dup2(int(f.Fd()), 2)
	fmt.Fprintf(os.Stderr, "\n==== Picman %s · %s · macOS %s · %s · pid %d ====\n",
		picman.BuildLabel(), runtime.GOARCH, macOSVersion(), time.Now().Format("2006-01-02 15:04:05"), os.Getpid())
}

// isTerminal reports whether stderr is a terminal (not /dev/null, which
// LaunchServices gives an app started from Finder).
func isTerminal() bool {
	_, err := unix.IoctlGetTermios(2, unix.TIOCGETA)
	return err == nil
}

func macOSVersion() string {
	v, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		return "?"
	}
	return v
}
