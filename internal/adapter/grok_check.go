package adapter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// GrokTestedBuild is the exact build tested for command prompts and
// the legacy Claude compatibility setting's diagnostic.
const GrokTestedBuild = "grok 2.0.25 (d45bc0d81417, public 1.0.116) [unified]"

// Grok can create docs, logs and sandbox files even during inspection. Keep
// these calls away from the user's login, configuration, and project. Don't
// use the general help fallback here: Grok can treat "chat" as a prompt.
type grokCheck struct {
	root, cwd, home string
}

func newGrokCheck(parent string) (grokCheck, error) {
	dir, err := os.MkdirTemp(parent, "a2h-grok-check-*")
	if err != nil {
		return grokCheck{}, err
	}
	// Grok refuses a symlinked configuration home in the sandbox. macOS
	// commonly puts the temporary folder under /var -> /private/var.
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		os.RemoveAll(dir)
		return grokCheck{}, err
	}
	c := grokCheck{root: root, cwd: filepath.Join(root, "project"), home: filepath.Join(root, GrokHomeRel)}
	for _, d := range []string{c.home, filepath.Join(root, "temp"), filepath.Join(root, GrokUserHomeRel)} {
		if err := os.Mkdir(d, 0700); err != nil {
			c.close()
			return grokCheck{}, err
		}
	}
	if err := grokEmptyProject(c.cwd); err != nil {
		c.close()
		return grokCheck{}, err
	}
	return c, nil
}

// Stop parent repository discovery even when TMPDIR is inside a project.
// An empty .git directory alone is ignored by Grok.
func grokEmptyProject(dir string) error {
	git := filepath.Join(dir, ".git")
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(git, d), 0700); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0600)
}

var errGrokWritableTemp = errors.New("Grok cannot check a read-only profile inside a writable temporary folder")

func grokFallbackDir() string {
	if runtime.GOOS == "darwin" {
		return "/Users/Shared"
	}
	return "/dev/shm"
}

// An isolated HOME can itself be under /tmp. If Grok rejected the inspection
// folder for that reason, move only the empty project to a private directory
// outside its temp grants. Keep all Agent files and settings in the same home.
func (c *grokCheck) moveEmptyProject() error {
	base := grokFallbackDir()
	if st, err := os.Lstat(base); err != nil || !st.IsDir() || st.Mode()&os.ModeSticky == 0 {
		return errGrokWritableTemp
	}
	dir, err := os.MkdirTemp(base, "a2h-grok-project-*")
	if err != nil {
		return err
	}
	if err := grokEmptyProject(dir); err != nil {
		os.RemoveAll(dir)
		return err
	}
	c.cwd = dir
	return nil
}

func (c grokCheck) close() { os.RemoveAll(c.root) }

func (c grokCheck) run(exe string, args ...string) (string, error) {
	res := runBounded(boundedCommand{
		Exe: exe, Args: args, Dir: c.cwd,
		Env: []string{
			"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "NO_COLOR=1", "TERM=dumb",
			"HOME=" + filepath.Join(c.root, GrokUserHomeRel), "GROK_HOME=" + c.home,
			"TMPDIR=" + filepath.Join(c.root, "temp"),
		},
	})
	if res.Err != nil {
		// Raw diagnostics can contain the body of a config file.
		if strings.Contains(res.Stderr, "workspace_write = false") && strings.Contains(res.Stderr, "still writable through another grant") {
			return "", errGrokWritableTemp
		}
		if strings.Contains(res.Stderr, "could not enforce its deny list on Linux") {
			return "", errors.New("Grok requires bubblewrap and kernel support for its Linux sandbox")
		}
		if res.timedOut {
			return "", fmt.Errorf("Grok inspection timed out after %s", boundedTimeout)
		}
		return "", res.Err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// A generic "agent" executable or another tool called "grok" is not enough.
// Outside injected test probes, a reported -test version must never bypass
// the capability and native checks.
var grokVersionLine = regexp.MustCompile(`^grok [0-9]+\.[0-9]+\.[0-9]+( .*)?$`)

func grokVersion(exe string) (string, error) {
	c, err := newGrokCheck("")
	if err != nil {
		return "", err
	}
	defer c.close()
	v, err := c.run(exe, "--version")
	if err != nil {
		return "", err
	}
	if !grokVersionLine.MatchString(v) || isTestHostVersion(v) {
		return "", fmt.Errorf("expected Grok Build CLI from the grok executable")
	}
	return v, nil
}

func grokHelp(exe string) (string, error) {
	c, err := newGrokCheck("")
	if err != nil {
		return "", err
	}
	defer c.close()
	help, err := c.run(exe, "--help")
	if err != nil {
		return "", err
	}
	if !strings.Contains(help, "Grok Build") || !strings.Contains(help, "Usage: grok ") {
		return "", fmt.Errorf("unrecognized Grok Build CLI help")
	}
	// Build 2.0.25 hides --trust and --no-leader in the help text but
	// lists both in its top-level completion options. Read the option list
	// as plain data. Never source a script or grant trust during check.
	if !helpHasFlag(help, "--trust") || !helpHasFlag(help, "--no-leader") {
		options, err := c.run(exe, "completions", "bash")
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(options, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), `opts="`) && flagTokenPresent(line, "--permission-mode") && flagTokenPresent(line, "--sandbox") {
				for _, option := range []string{"--trust", "--no-leader"} {
					if flagTokenPresent(line, option) {
						help += "\n" + option
					}
				}
				break
			}
		}
	}
	return help, nil
}
