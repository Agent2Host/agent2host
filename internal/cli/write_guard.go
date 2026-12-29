package cli

import (
	"fmt"
	"io"

	"github.com/agent2host/agent2host/internal/adapter"
)

// cmdWriteGuard answers Kiro's hook protocol: 0 lets the write go on to Kiro's
// own rules, 2 blocks it and shows the message to the model.
func cmdWriteGuard(root string, stdin io.Reader, stderr io.Writer) int {
	payload, err := io.ReadAll(stdin)
	if err == nil {
		err = adapter.CheckGuardedWrite(root, payload)
	}
	if err != nil {
		fmt.Fprintln(stderr, "Agent2Host blocked this write:", err)
		return 2
	}
	return 0
}
