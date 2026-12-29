package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
	"golang.org/x/sys/unix"
)

// Keep Git's identity, ignored paths and LFS staging behavior without
// linking a writable .gitconfig, credentials, hooks or executable aliases.
// Repository and worktree overrides still apply normally inside the session.
func prepareGrokGitConfig(p Prepared, xdg string, readOnly bool) error {
	if !filepath.IsAbs(xdg) {
		xdg = filepath.Join(p.UserHome, ".config")
	}
	values := grokGitSettings(p, xdg)
	if values == nil {
		// Requiring an explicit identity alone cannot protect "git add".
		if !readOnly {
			return errors.New("runtime: cannot read global Git settings for a writable Grok session. Check the system Git and global Git configuration to preserve ignore rules and LFS filters")
		}
		values = map[string]string{"user.useconfigonly": "true"}
	}
	// Git normally finds these even without a gitconfig. Point Git at its
	// original files, never copy arbitrary user-specified files into HOME.
	for key, name := range map[string]string{"core.excludesfile": "ignore", "core.attributesfile": "attributes"} {
		path, configured := values[key]
		if !configured {
			path = filepath.Join(xdg, "git", name)
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			}
		} else if rel, ok := strings.CutPrefix(path, "~/"); ok {
			path = p.UserHome + "/" + rel
		}
		if strings.ContainsAny(path, "\r\n") {
			return errors.New("runtime: cannot preserve a multiline Git rules path in a Grok session")
		}
		values[key] = path
	}
	body := grokGitConfig(values)
	if body == "" {
		return nil
	}
	return createFile(filepath.Join(p.Private, adapter.GrokUserHomeRel, ".gitconfig"), []byte(body), 0600)
}

// Resolve conditional includes in the approved project. --global alone can
// skip the XDG file. Never run a project-supplied git or inherit overrides.
func grokGitSettings(p Prepared, xdg string) map[string]string {
	found := false
	for _, file := range []string{filepath.Join(xdg, "git", "config"), filepath.Join(p.UserHome, ".gitconfig")} {
		if _, err := os.Lstat(file); os.IsNotExist(err) {
			continue
		}
		// Git can silently skip an unreadable file and return older settings.
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() || unix.Access(file, unix.R_OK) != nil {
			return nil
		}
		found = true
	}
	if !found {
		return map[string]string{}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const keys = `^((user|author|committer)\.(name|email)|user\.useconfigonly|core\.(excludesfile|attributesfile)|filter\.lfs\.(clean|smudge|process|required))$`
	git := "/usr/bin/git"
	if _, err := os.Stat(git); os.IsNotExist(err) {
		git = "/run/current-system/sw/bin/git" // NixOS
	}
	cmd := exec.CommandContext(ctx, git, "config", "--includes", "--show-scope", "-z", "--get-regexp", keys)
	cmd.Dir = p.WorkingDir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + p.UserHome, "XDG_CONFIG_HOME=" + xdg,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	const maxBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(stdout, maxBytes+1))
	_ = stdout.Close()
	waitErr := cmd.Wait()
	if err != nil || len(raw) > maxBytes || ctx.Err() != nil {
		return nil
	}
	if waitErr != nil {
		if cmd.ProcessState.ExitCode() == 1 && len(raw) == 0 { // No matching keys.
			return map[string]string{}
		}
		return nil
	}
	return parseGrokGitSettings(string(raw))
}

func parseGrokGitSettings(raw string) map[string]string {
	values := map[string]string{}
	for raw != "" {
		scope, rest, ok := strings.Cut(raw, "\x00")
		entry, next, complete := strings.Cut(rest, "\x00")
		if !ok || !complete {
			return nil
		}
		raw = next
		if scope != "global" {
			continue
		}
		key, value, hasValue := strings.Cut(entry, "\n")
		if !hasValue && (key == "user.useconfigonly" || key == "filter.lfs.required") {
			value = "true"
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil
		}
		values[key] = value
	}
	return values
}

func grokGitConfig(values map[string]string) string {
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	var out strings.Builder
	write := func(section string, keys ...string) {
		header := "[" + section + "]\n"
		for _, key := range keys {
			if value, ok := values[section+"."+key]; ok {
				out.WriteString(header + "\t" + key + " = \"" + escape.Replace(value) + "\"\n")
				header = ""
			}
		}
	}
	write("user", "name", "email", "useconfigonly")
	write("author", "name", "email")
	write("committer", "name", "email")
	write("core", "excludesfile", "attributesfile")
	out.WriteString(grokLFSConfig(values))
	return out.String()
}

// Filters are shell commands. Accept only literal forms installed by Git LFS,
// including --skip-smudge. Keep LFS required even if a helper is unavailable
// or custom, so git add fails instead of silently storing the entire asset.
func grokLFSConfig(values map[string]string) string {
	var filters strings.Builder
	for _, key := range []string{"clean", "smudge", "process"} {
		value, ok := values["filter.lfs."+key]
		if !ok {
			continue
		}
		switch key + "=" + value {
		case "clean=git-lfs clean -- %f",
			"smudge=git-lfs smudge -- %f", "smudge=git-lfs smudge --skip -- %f",
			"process=git-lfs filter-process", "process=git-lfs filter-process --skip":
			filters.WriteString("\t" + key + " = " + value + "\n")
		default:
			return lfsRequired
		}
	}
	if _, ok := values["filter.lfs.required"]; !ok && filters.Len() == 0 {
		return ""
	}
	return lfsRequired + filters.String()
}

const lfsRequired = "[filter \"lfs\"]\n\trequired = true\n"
