package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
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

func TestCodeGuardExitStatus(t *testing.T) {
	for payload, want := range map[string]int{
		`{"tool_input":{"operation":"search_symbols"}}`:                  0,
		`{"tool_input":{"operation":"pattern_search"}}`:                  0,
		`{"tool_input":{"operation":"pattern_rewrite","dry_run":false}}`: 2,
		`{"tool_input":{"operation":"rename_symbol"}}`:                   2,
		`{"tool_input":{"operation":"apply_code_action"}}`:               2,
		`{"tool_input":{"operation":"format"}}`:                          2,
		`{"tool_input":{"operation":"unheard_of"}}`:                      2,
		`{"tool_input":{}}`: 2,
		"not json":          2,
	} {
		if got := cmdCodeGuard(strings.NewReader(payload), io.Discard); got != want {
			t.Errorf("%s: exit %d, want %d", payload, got, want)
		}
	}
}

// A write that is too large to check is blocked. The Host must still be able to
// finish sending it, or it might not wait for the answer.
func TestGuardInputHasALimit(t *testing.T) {
	root := t.TempDir()
	call := `{"cwd":"` + root + `","tool_input":{"path":"a.txt"}}`
	pad := func(size int) *strings.Reader { return strings.NewReader(call + strings.Repeat(" ", size-len(call))) }
	for _, tc := range []struct {
		size    int
		blocked bool
	}{{maxGuardInput, false}, {maxGuardInput + 1, true}, {3 * maxGuardInput, true}} {
		write, message := pad(tc.size), pad(tc.size)
		var why, answer bytes.Buffer
		if got := cmdWriteGuard(root, write, &why); (got == 2) != tc.blocked || write.Len() != 0 {
			t.Errorf("%d bytes: exit %d, %d bytes not read, %s", tc.size, got, write.Len(), why.String())
		}
		if tc.blocked && !strings.Contains(why.String(), "too large") {
			t.Errorf("%d bytes: no reason in %q", tc.size, why.String())
		}
		cmdMessageGuard(root, message, &answer)
		if strings.Contains(answer.String(), "too large") != tc.blocked || message.Len() != 0 {
			t.Errorf("%d bytes: %d bytes not read, %s", tc.size, message.Len(), answer.String())
		}
		// The rest is read, but not kept.
		if payload, _ := readGuardInput(pad(tc.size)); len(payload) > maxGuardInput+1 {
			t.Errorf("%d bytes: %d bytes in memory", tc.size, len(payload))
		}
	}
}

func TestMessageGuardAnswers(t *testing.T) {
	dir := t.TempDir()
	const from = `"conversationId":"child","rootConversationId":"main"`
	for _, tc := range []struct {
		payload string
		blocked bool
	}{
		{`{` + from + `}`, false},
		{`{` + from + `,"toolCall":{"name":"send_message","args":{"Recipient":"main"}}}`, false},
		{`{` + from + `,"toolCall":{"name":"send_message","args":{"Recipient":"../main"}}}`, true},
		{"not json", true},
	} {
		var out bytes.Buffer
		if code := cmdMessageGuard(dir, strings.NewReader(tc.payload), &out); code != 0 {
			t.Errorf("%s: exit %d", tc.payload, code)
		}
		answer := map[string]string{}
		if err := json.Unmarshal(out.Bytes(), &answer); err != nil {
			t.Errorf("%s: %v in %q", tc.payload, err, out.String())
		}
		if (answer["decision"] == "deny") != tc.blocked || tc.blocked && answer["reason"] == "" {
			t.Errorf("%s: %v", tc.payload, answer)
		}
	}
}

// Hosts start these commands by name, so a2h itself must know them.
func TestGuardCommandsAnswerThroughTheProgram(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		payload string
		code    int
		stdout  string
	}{
		{[]string{adapter.WriteGuardCommand, t.TempDir()}, `{"cwd":"/","tool_input":{}}`, 2, ""},
		{[]string{adapter.CodeGuardCommand}, `{"tool_input":{"operation":"format"}}`, 2, ""},
		{[]string{adapter.MessageGuardCommand, t.TempDir()}, `{"toolCall":{"args":{"Recipient":""}}}`, 0, `"decision":"deny"`},
	} {
		file := filepath.Join(t.TempDir(), "stdin")
		if err := os.WriteFile(file, []byte(tc.payload), 0o600); err != nil {
			t.Fatal(err)
		}
		stdin, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = stdin
		var out bytes.Buffer
		code := Main(append([]string{"a2h"}, tc.args...), &out, io.Discard)
		os.Stdin = old
		stdin.Close()
		if code != tc.code || !strings.Contains(out.String(), tc.stdout) {
			t.Errorf("%v: exit %d, output %q", tc.args, code, out.String())
		}
	}
}
