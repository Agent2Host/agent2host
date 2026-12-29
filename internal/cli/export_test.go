package cli

// SetStdinTTYForTest makes run believe that its input is, or is not, a terminal.
func SetStdinTTYForTest(terminal bool) func() {
	prev := stdinIsTTY
	stdinIsTTY = func() bool { return terminal }
	return func() { stdinIsTTY = prev }
}
