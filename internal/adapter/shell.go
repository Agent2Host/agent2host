package adapter

import "strings"

// ShellJoin preserves argv boundaries for Hosts that only accept a command string.
func ShellJoin(argv []string) string {
	parts := make([]string, 0, len(argv))
	for _, a := range argv {
		parts = append(parts, ShellQuote(a))
	}
	return strings.Join(parts, " ")
}

// ShellQuote quotes one argument for a POSIX shell. Path tokens inside it are
// switched to their shell form, so Runtime knows the value it substitutes must
// be escaped for single quotes. Tokens elsewhere are substituted as they are.
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	s = ReplacePathTokens(strings.ReplaceAll(s, "'", `'\''`), func(token string, shell bool) (string, bool) {
		return shellTokenPrefix + strings.TrimPrefix(token, tokenPrefix), !shell
	})
	return "'" + s + "'"
}

const (
	tokenPrefix      = "$A2H_"
	shellTokenPrefix = "$A2H_SHELL_"
)

var pathTokens = []string{
	WorkspaceToken, PrivateToken, HomeToken, AuthProfileToken, WorkingDirToken, UserHomeToken, RunIDToken,
}

// ReplacePathTokens calls replace for each path token in s, in one pass. shell
// is true for the form ShellQuote writes. A longer name that only starts like
// a token, such as $A2H_WORKSPACE_NOTES, is left alone, and so is a token for
// which replace returns false.
func ReplacePathTokens(s string, replace func(token string, shell bool) (string, bool)) string {
	var b strings.Builder
	for {
		i := strings.Index(s, tokenPrefix)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		end := 1
		for end < len(s) && isEnvNameByte(s[end]) {
			end++
		}
		name := s[:end]
		s = s[end:]
		token, shell := name, false
		if rest, ok := strings.CutPrefix(name, shellTokenPrefix); ok {
			token, shell = tokenPrefix+rest, true
		}
		if StringSetContains(pathTokens, token) {
			if value, ok := replace(token, shell); ok {
				b.WriteString(value)
				continue
			}
		}
		b.WriteString(name)
	}
}

func isEnvNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func DerefArgs(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

func DerefFiles(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}
