//go:build !darwin

package runtime

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Positions in /proc/<pid>/stat, counted from the field after the program name.
const (
	statState   = 0
	statParent  = 1
	statStarted = 19
)

// processStat splits /proc/<pid>/stat. The program name is in parentheses and
// can contain spaces and parentheses itself.
func processStat(pid int) (name string, fields []string) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	first, last := strings.IndexByte(string(raw), '('), strings.LastIndexByte(string(raw), ')')
	if err != nil || first < 0 || last < first {
		return "", nil
	}
	if fields = strings.Fields(string(raw[last+1:])); len(fields) <= statStarted {
		return "", nil
	}
	return string(raw[first+1 : last]), fields
}

// processStopped reports whether the process is suspended.
func processStopped(pid int) bool {
	_, fields := processStat(pid)
	return fields != nil && fields[statState] == "T"
}

// processStarted returns when a running process was started, or 0.
func processStarted(pid int) int64 {
	_, fields := processStat(pid)
	if fields == nil || fields[statState] == "Z" {
		return 0
	}
	started, _ := strconv.ParseInt(fields[statStarted], 10, 64)
	return started
}

// processTable lists the processes that /proc shows.
func processTable() []processInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var table []processInfo
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		name, fields := processStat(pid)
		if fields == nil {
			continue
		}
		parent, _ := strconv.Atoi(fields[statParent])
		started, _ := strconv.ParseInt(fields[statStarted], 10, 64)
		table = append(table, processInfo{processID: processID{pid: pid, started: started}, parent: parent, name: name})
	}
	return table
}
