//go:build !darwin

package runtime

import (
	"bytes"
	"fmt"
	"os"
)

// processStopped reports whether the process is suspended. The state is the
// first field after the program name, which is in parentheses.
func processStopped(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return err == nil && bytes.HasPrefix(stat[bytes.LastIndexByte(stat, ')')+1:], []byte(" T"))
}
