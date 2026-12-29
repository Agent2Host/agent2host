package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/agent2host/agent2host/internal/adapter"
)

// cmdWriteGuard answers Kiro's hook protocol: 0 lets the write go on to Kiro's
// own rules, 2 blocks it and shows the message to the model.
func cmdWriteGuard(root string, stdin io.Reader, stderr io.Writer) int {
	return answerGuard(stdin, stderr, func(payload []byte) error {
		return adapter.CheckGuardedWrite(root, payload)
	})
}

// cmdCodeGuard does the same for Kiro's code tool.
func cmdCodeGuard(stdin io.Reader, stderr io.Writer) int {
	return answerGuard(stdin, stderr, adapter.CheckGuardedCode)
}

// cmdMessageGuard answers Antigravity CLI's hook protocol. Only a JSON answer
// blocks a call there; the exit status does not.
func cmdMessageGuard(dir string, stdin io.Reader, stdout io.Writer) int {
	payload, err := readGuardInput(stdin)
	if err == nil {
		err = adapter.CheckGuardedMessage(dir, payload)
	}
	answer := map[string]string{}
	if err != nil {
		answer = map[string]string{"decision": "deny", "reason": "Agent2Host blocked this message: " + err.Error()}
	}
	if json.NewEncoder(stdout).Encode(answer) != nil {
		return 1
	}
	return 0
}

// maxGuardInput is far more than one tool call needs.
const maxGuardInput = 8 << 20

var errGuardInput = errors.New("the tool call is too large to check")

// readGuardInput reads the tool call that a Host sends. A larger one is read to
// its end too: a Host that cannot finish writing might not wait for the answer.
func readGuardInput(stdin io.Reader) ([]byte, error) {
	payload, err := io.ReadAll(io.LimitReader(stdin, maxGuardInput+1))
	if err == nil && len(payload) > maxGuardInput {
		_, _ = io.Copy(io.Discard, stdin)
		err = errGuardInput
	}
	return payload, err
}

func answerGuard(stdin io.Reader, stderr io.Writer, check func([]byte) error) int {
	payload, err := readGuardInput(stdin)
	if err == nil {
		err = check(payload)
	}
	if err != nil {
		fmt.Fprintln(stderr, "Agent2Host blocked this write:", err)
		return 2
	}
	return 0
}
