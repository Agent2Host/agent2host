package cli

import (
	"io"
	"strings"
	"testing"
)

func TestWriteGuardExitStatus(t *testing.T) {
	root := t.TempDir()
	for payload, want := range map[string]int{
		`{"cwd":"` + root + `","tool_input":{"path":"a.txt"}}`:    0,
		`{"cwd":"` + root + `","tool_input":{"path":"../a.txt"}}`: 2,
		"not json": 2,
	} {
		if got := cmdWriteGuard(root, strings.NewReader(payload), io.Discard); got != want {
			t.Errorf("%s: exit %d, want %d", payload, got, want)
		}
	}
}
