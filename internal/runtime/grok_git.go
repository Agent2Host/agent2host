package runtime

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
	"golang.org/x/sys/unix"
)

// Do not link a user's Git config into the disposable HOME. It can also
// contain credentials, aliases, hooks and includes. Snapshot only global
// identity settings for this project. Git still applies repository and
// worktree overrides normally, including changes made during the session.
func prepareGrokGitIdentity(p Prepared, xdg string) error {
	if !filepath.IsAbs(xdg) {
		xdg = filepath.Join(p.UserHome, ".config")
	}
	dest := filepath.Join(p.Private, adapter.GrokUserHomeRel, ".gitconfig")
	found := false
	for _, file := range []string{filepath.Join(xdg, "git", "config"), filepath.Join(p.UserHome, ".gitconfig")} {
		if _, err := os.Lstat(file); os.IsNotExist(err) {
			continue
		}
		// Git can silently skip an unreadable file and return an older
		// identity. Never guess which settings would have taken priority.
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() || unix.Access(file, unix.R_OK) != nil {
			return createFile(dest, []byte(noGuessedIdentity), 0600)
		}
		found = true
	}
	if found {
		if body := grokGitIdentity(p, xdg); body != "" {
			return createFile(dest, []byte(body), 0600)
		}
	}
	return nil
}

// A missing Git binary or unreadable configuration should not block a Grok
// session. In that case avoid guessing a committer from the OS account.
const noGuessedIdentity = "[user]\n\tuseConfigOnly = true\n"

func grokGitIdentity(p Prepared, xdg string) string {
	// Query Git in the approved folder so includeIf can match gitdir,
	// onbranch and remote URLs. --global alone can skip the XDG file.
	// Never run a project-supplied git or inherit credential overrides.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const keys = `^((user|author|committer)\.(name|email)|user\.useconfigonly)$`
	cmd := exec.CommandContext(ctx, "/usr/bin/git", "config", "--includes", "--show-scope", "-z", "--get-regexp", keys)
	cmd.Dir = p.WorkingDir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + p.UserHome, "XDG_CONFIG_HOME=" + xdg,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return noGuessedIdentity
	}
	const maxBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(stdout, maxBytes+1))
	_ = stdout.Close()
	waitErr := cmd.Wait()
	if err != nil || len(raw) > maxBytes || ctx.Err() != nil {
		return noGuessedIdentity
	}
	if waitErr != nil {
		if cmd.ProcessState.ExitCode() == 1 && len(raw) == 0 { // No matching keys.
			return ""
		}
		return noGuessedIdentity
	}
	return gitIdentityConfig(string(raw))
}

func gitIdentityConfig(raw string) string {
	values := map[string]string{}
	for raw != "" {
		scope, rest, ok := strings.Cut(raw, "\x00")
		entry, next, complete := strings.Cut(rest, "\x00")
		if !ok || !complete {
			return noGuessedIdentity
		}
		raw = next
		if scope != "global" {
			continue
		}
		key, value, hasValue := strings.Cut(entry, "\n")
		if !hasValue && key == "user.useconfigonly" {
			value = "true"
		}
		if strings.ContainsAny(value, "\r\n") {
			return noGuessedIdentity
		}
		values[key] = value
	}
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	var out strings.Builder
	for _, section := range []string{"user", "author", "committer"} {
		header := "[" + section + "]\n"
		for _, key := range []string{"name", "email", "useconfigonly"} {
			if value, ok := values[section+"."+key]; ok {
				out.WriteString(header + "\t" + key + " = \"" + escape.Replace(value) + "\"\n")
				header = ""
			}
		}
	}
	return out.String()
}
