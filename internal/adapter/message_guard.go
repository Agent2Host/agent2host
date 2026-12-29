package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// MessageGuardCommand is the hidden a2h command behind AntigravityMessageGuard.
const MessageGuardCommand = "antigravity-message-guard"

// AntigravityHookName is the name of an entry in the session's hooks file. It
// must be new in each run: with an entry of the same name and "enabled": false,
// a hooks file of the project turned the Agent's hooks off (agy 1.6.4).
func AntigravityHookName(kind string) string { return "a2h-" + kind + "-" + RunIDToken }

// AntigravityMessageHook names the entry with AntigravityMessageGuard.
var AntigravityMessageHook = AntigravityHookName("messages")

// AntigravityMessageGuard is the hooks entry of an Agent with limits. The tool
// send_message also reaches the user's other conversations, and Antigravity CLI
// (1.6.4) does not ask about it. Leaving the tool out is not enough: every
// subagent gets it, because its result comes back that way. So the hook notes
// the conversations of this session, and only those can receive a message.
func AntigravityMessageGuard() map[string]any {
	const blocked = `{"decision":"deny","reason":"Agent2Host could not check this message."}`
	command := ShellJoin([]string{"echo", blocked})
	if exe, err := os.Executable(); err == nil && filepath.IsAbs(exe) {
		// Antigravity CLI makes the call after any answer that is not JSON.
		command = ShellJoin([]string{
			"/bin/sh", "-c", `"$@" || echo '` + blocked + `'`, "a2h-guard", exe, MessageGuardCommand, PrivateToken + "/conversations",
		})
	}
	hook := map[string]any{"type": "command", "command": command}
	return map[string]any{
		"SessionStart": []any{hook},
		"PreToolUse":   []any{map[string]any{"matcher": "send_message", "hooks": []any{hook}}},
	}
}

var antigravityConversation = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// guardedMessageWait is how long a new subagent may take to report that it has
// started. Its parent can already write to it before that.
var guardedMessageWait = 3 * time.Second

// CheckGuardedMessage reads one payload of these two hooks. It notes in dir who
// belongs to the session, and returns an error for a message to anybody else.
func CheckGuardedMessage(dir string, payload []byte) error {
	var event struct {
		Conversation string `json:"conversationId"`
		Root         string `json:"rootConversationId"`
		ToolCall     *struct {
			Args struct {
				Recipient string `json:"Recipient"`
			} `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("unreadable hook input: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, id := range []string{event.Conversation, event.Root} {
		if antigravityConversation.MatchString(id) {
			if err := os.WriteFile(filepath.Join(dir, id), nil, 0o600); err != nil {
				return err
			}
		}
	}
	if event.ToolCall == nil {
		return nil
	}
	to := event.ToolCall.Args.Recipient
	if to == "@children" { // all subagents of the caller
		return nil
	}
	if antigravityConversation.MatchString(to) {
		for end := time.Now().Add(guardedMessageWait); ; time.Sleep(50 * time.Millisecond) {
			if exists(filepath.Join(dir, to)) {
				return nil
			}
			if time.Now().After(end) {
				break
			}
		}
	}
	return fmt.Errorf("this Agent has limits, so it can only write to its own subagents and to the agent that started it")
}
