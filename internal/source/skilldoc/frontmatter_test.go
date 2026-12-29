package skilldoc

import (
	"strings"
	"testing"
)

func TestSplitRecognizesOnlyLeadingYAMLMapping(t *testing.T) {
	for _, plain := range []string{
		"intro\n---\nname: inline\n---\n",
		"\n---\nname: late\n---\n",
		" ---\nname: indented\n---\n",
		"---\n# A section\n\nSome prose.\n---\n",
		"---\n- a list\n---\n",
		"---\n---\n",
		"---\nname: missing end\n",
		"---\nname: not closed\n----\n",
		"---\nname: broken\ndescription: [\n---\n",
		"---\nname: one\nname: two\n---\n",
		"---\nname: one\n...\nnot YAML\n---\n",
		"\ufeff---\r\n# Heading\r\n---\r\n",
	} {
		if fields, body := Split([]byte(plain)); fields != nil || string(body) != plain {
			t.Errorf("ordinary text %q was split into %v and %q", plain, fields, body)
		}
	}
	body := "\r\n# Keep this whitespace \t\r\n---\r\nname: literal\n---\nend"
	for _, prefix := range []string{
		"---\nname: old\n---\n",
		"\ufeff---\r\nname: old\r\n---\r\n",
		"--- \nname: old\ndescription: |\n  ---\n  line\n--- \n",
		"---\n{name: old, model: test}\n---\n",
	} {
		fields, got := Split([]byte(prefix + body))
		if fields["name"].Value != "old" || string(got) != body {
			t.Errorf("prefix %q: fields=%v body=%q", prefix, fields, got)
		}
	}
	if fields, got := Split([]byte("---\nname: old\n---")); fields["name"].Value != "old" || len(got) != 0 {
		t.Errorf("closing marker at EOF: fields=%v body=%q", fields, got)
	}
}

func TestFrontmatterWarningPolicy(t *testing.T) {
	silent := "---\nname: example\ndescription: >-\n  Same\n  text\nlicense: MIT\nversion: 1.0\nmetadata:\n  author: test\n---\nmodel: body\n"
	if got := Warnings([]byte(silent), "example", "Same text"); len(got) != 0 {
		t.Fatalf("matching or inert metadata: %v", got)
	}
	warnings := Warnings([]byte("---\nmodel: private-model\nfuture-host-option: true\n---\n"), "example", "d")
	if len(warnings) != 2 || !strings.Contains(warnings[0].Detail, "future-host-option") || !strings.Contains(warnings[1].Detail, "model") {
		t.Fatalf("ignored extensions not listed in stable order: %v", warnings)
	}
}

func TestMatchesRequiresStringsAndOnlyIdentity(t *testing.T) {
	if !Matches([]byte("---\nname: x\ndescription: 'true'\n---\n"), "x", "true") {
		t.Fatal("quoted description rejected")
	}
	for _, raw := range []string{
		"---\nname: x\ndescription: true\n---\n",
		"---\nname: x\ndescription: 'true'\nversion: 1\n---\n",
		"---\nname: x\ndescription: 'true'\nhooks: {}\n---\n",
	} {
		if Matches([]byte(raw), "x", "true") {
			t.Fatalf("invalid header accepted: %q", raw)
		}
	}
}
