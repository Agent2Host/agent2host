package adapter

// launchProtectedEnv is the closed set of process keys that Agent secrets
// must never inject or override. Launch and Host-state bind own these values.
var launchProtectedEnv = map[string]bool{
	"HOME": true, "PATH": true, "USER": true, "LOGNAME": true, "SHELL": true,
	"KIRO_HOME": true, "CODEX_HOME": true, "CLAUDE_CONFIG_DIR": true,
	"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "DYLD_INSERT_LIBRARIES": true,
	"DYLD_LIBRARY_PATH": true, "PYTHONPATH": true, "PYTHONHOME": true,
	"DYLD_FRAMEWORK_PATH": true, "LD_AUDIT": true,
	"BASH_ENV": true, "ENV": true, "ZDOTDIR": true, "IFS": true,
	"PYTHONSTARTUP": true, "PERL5OPT": true, "RUBYOPT": true, "JAVA_TOOL_OPTIONS": true,
	"NODE_OPTIONS": true, "NODE_PATH": true, "PERL5LIB": true, "RUBYLIB": true,
	"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true,
	"GIT_SSH_COMMAND": true, "GIT_CONFIG_PARAMETERS": true, "GIT_CONFIG_COUNT": true,
}

// LaunchProtectedEnv reports whether a process key is owned by launch or Host bind.
func LaunchProtectedEnv(name string) bool {
	return launchProtectedEnv[name]
}
