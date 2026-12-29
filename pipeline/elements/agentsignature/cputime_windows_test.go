package agentsignature

import (
	"syscall"
	"testing"
	"time"
)

// cpuTime gives the processor time this process has used. Other work on the
// machine isn't in it.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	var created, ended, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(process, &created, &ended, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	// Each is a count of 100 nanoseconds.
	count := func(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration(100 * (count(kernel) + count(user)))
}
