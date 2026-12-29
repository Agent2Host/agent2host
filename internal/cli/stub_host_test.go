package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

// TestMain lets the test binary answer `codex mcp list --json` the way Codex
// does: it reports the servers its own -c arguments turn on.
func TestMain(m *testing.M) {
	if strings.HasSuffix(strings.Join(os.Args, " "), " mcp list --json") {
		os.Exit(answerCodexList(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func answerCodexList(args []string) int {
	var pairs []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c" {
			pairs = append(pairs, args[i+1])
		}
	}
	doc, err := adapter.ParseTOMLMap([]byte(strings.Join(pairs, "\n") + "\n"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	list := []map[string]any{}
	servers, _ := adapter.TOMLTable(doc, "mcp_servers")
	for name, raw := range servers {
		entry := raw.(map[string]any)
		on := entry["enabled"] != false
		entry["type"] = "stdio"
		list = append(list, map[string]any{"name": name, "enabled": on, "transport": entry})
	}
	_ = json.NewEncoder(os.Stdout).Encode(list)
	return 0
}

func stubHostPath(file string) (string, error) {
	if file == "codex" {
		return os.Executable()
	}
	return "/opt/" + file, nil
}

// stubHostScript is a Host that also lists its tool servers or plugins when asked.
func stubHostScript(body string) string {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return "#!/bin/sh\ncase \"$*\" in *\"mcp list --json\") exec '" + exe + "' \"$@\" ;; \"plugin list --json\") echo '[]'; exit ;; esac\n" + body + "\n"
}
