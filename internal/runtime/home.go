package runtime

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/agent2host/agent2host/internal/adapter"
	srcpath "github.com/agent2host/agent2host/internal/source/path"
)

// ValidateHome checks the resolved data directory without creating it. Legacy
// installations have no ownership marker. Only known top-level entries of the
// right type are admissible, and none may redirect operations through a link.
func ValidateHome(home string) error {
	info, err := os.Lstat(home)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("invalid --home %q. Choose an empty directory", home)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "space", runsDirName, recordsDirName, quarantineDirName, adapter.AuthProfilesDirName, adapter.HostAuthDirName:
			if entry.IsDir() {
				continue
			}
		case ".DS_Store":
			if entry.Type().IsRegular() {
				continue
			}
		}
		return fmt.Errorf("refusing --home %q because of unexpected entry %q. Choose an empty directory or a dedicated subdirectory such as %q", home, entry.Name(), filepath.Join(home, ".a2h"))
	}
	return nil
}

// CheckWorkRootOutsideHome excludes the data directory and its descendants.
// A project may itself contain home, e.g. when the project is the user's home.
func CheckWorkRootOutsideHome(home, workRoot string) error {
	data, err := os.Stat(home)
	if os.IsNotExist(err) {
		home, err = srcpath.ResolveRoot(home)
	}
	if err != nil {
		return err
	}
	root, err := srcpath.ResolveRoot(workRoot)
	if err != nil {
		return err
	}
	// Walk up from the work root, including any missing fixed suffix. Comparing
	// directory identities also covers case aliases on macOS.
	for dir := root; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if dir == home || (data != nil && info != nil && os.SameFile(data, info)) {
			return fmt.Errorf("refusing work root %q inside Agent2Host home %q. Choose a project or fixed work root outside the data directory", root, home)
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}
