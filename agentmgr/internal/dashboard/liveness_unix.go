// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

//go:build darwin || linux

package dashboard

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// isProcessAlive checks whether pid exists and, if procStart is non-empty,
// whether its OS start time matches procStart to guard against PID reuse.
func isProcessAlive(pid int, procStart string) bool {
	if pid <= 0 {
		return false
	}
	if err := unix.Kill(pid, 0); err != nil && !errors.Is(err, unix.EPERM) {
		return false
	}
	if procStart == "" {
		return true
	}
	cmdCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output() //#nosec G204 -- pid is a validated integer
	if err != nil {
		return false
	}
	actual := normalizeSpaces(string(out))
	expected := normalizeSpaces(procStart)
	if actual == "" {
		return false
	}
	if actual == expected {
		return true
	}
	// Claude Code writes procStart in UTC (time.ANSIC) while ps outputs local time.
	if actLocal, err := time.ParseInLocation(time.ANSIC, actual, time.Local); err == nil {
		if expUTC, err := time.ParseInLocation(time.ANSIC, expected, time.UTC); err == nil {
			diff := actLocal.Sub(expUTC)
			return diff >= -time.Second && diff <= time.Second
		}
	}
	return false
}

func normalizeSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// isLockHeld probes path using fcntl(F_GETLK) without acquiring a lock.
func isLockHeld(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0) //#nosec G304 -- probing local presence lock file
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	lk := unix.Flock_t{
		Type:   unix.F_WRLCK,
		Whence: io.SeekStart,
		Start:  0,
		Len:    0,
	}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lk); err != nil {
		return false, err
	}
	return lk.Type != unix.F_UNLCK, nil
}
