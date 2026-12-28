//go:build unix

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
	var used syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &used); err != nil {
		t.Fatal(err)
	}
	return time.Duration(used.Utime.Nano() + used.Stime.Nano())
}
