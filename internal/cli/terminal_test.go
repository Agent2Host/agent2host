package cli

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestIsTerminal(t *testing.T) {
	if os.Getenv("A2H_TEST_STDIN") != "" {
		if isTerminal(os.Stdin) {
			t.Log("stdin is a terminal")
		}
		return
	}
	// A character device, but not a terminal.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, f := range []*os.File{null, r} {
		if isTerminal(f) {
			t.Errorf("%s was taken for a terminal", f.Name())
		}
	}

	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("no script command to open a terminal with")
	}
	self := []string{os.Args[0], "-test.run=^TestIsTerminal$", "-test.v"}
	args := append([]string{"-q", os.DevNull}, self...)
	if runtime.GOOS == "linux" {
		args = []string{"-qec", strings.Join(self, " "), os.DevNull}
	}
	cmd := exec.Command(script, args...)
	cmd.Env = append(os.Environ(), "A2H_TEST_STDIN=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "stdin is a terminal") {
		t.Errorf("a real terminal was not recognized: %v\n%s", err, out)
	}
}
