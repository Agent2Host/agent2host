package adapter

import (
	"os"
	"strings"
)

// checkEnvAllow is the closed set of parent keys copied into Host inspection
// subprocesses (--version, --help, Codex features list). These commands must
// not inherit the caller environment, Host auth tokens, or Agent secrets.
var checkEnvAllow = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true,
	"TERM": true, "TERMINFO": true, "COLORTERM": true,
	"NO_COLOR": true, "FORCE_COLOR": true,
	"LC_COLLATE": true, "LC_MONETARY": true, "LC_NUMERIC": true, "LC_TIME": true, "LC_IDENTIFICATION": true,
	"LC_ADDRESS": true, "LC_MEASUREMENT": true, "LC_NAME": true, "LC_PAPER": true, "LC_TELEPHONE": true,
	"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "LC_MESSAGES": true,
	"TMPDIR": true, "TMP": true, "TEMP": true,
	"TZ": true,
}

// A non-nil empty slice prevents os/exec from falling back to os.Environ.
func checkProcessEnv() []string {
	return filterCheckEnv(os.Environ())
}

func filterCheckEnv(parent []string) []string {
	out := make([]string, 0, len(checkEnvAllow))
	for _, kv := range parent {
		if key, _, ok := strings.Cut(kv, "="); ok && checkEnvAllow[key] {
			out = append(out, kv)
		}
	}
	return out
}
