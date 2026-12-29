package grok

import (
	"bytes"
	"testing"
)

func TestDropOmittedMCPEnvVars(t *testing.T) {
	const drop = "env.\"OPT\" = \"${OPT}\"\n"
	const a = `[mcp_servers."first"]
command = "server"
args = ["env.\"OPT\" = \"${OPT}\""]
`
	const b = `env."OPT_EXTRA" = "${OPT_EXTRA}"
[mcp_servers."second"]
command = "other"
`
	const c = `[permission]
ask = ["Bash"]
`
	// A matching line outside the generated server sections must survive.
	policy := []byte(a + drop + b + drop + c + drop)
	original := bytes.Clone(policy)
	if got := DropOmittedMCPEnvVars(policy, []string{"OPT", "UNRELATED"}); string(got) != a+b+c+drop {
		t.Fatalf("unexpected filtering: %s", got)
	}
	if !bytes.Equal(policy, original) || !bytes.Equal(DropOmittedMCPEnvVars(policy, nil), original) {
		t.Fatal("changed the approved projection")
	}
}
