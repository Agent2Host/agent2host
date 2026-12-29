// Package skilldoc interprets optional Skill frontmatter without rewriting the
// source snapshot. SOPs and attachments are never parsed here.
package skilldoc

import (
	"bytes"
	"fmt"
	"io"
	"sort"

	"go.yaml.in/yaml/v3"

	"github.com/agent2host/agent2host/internal/source/rule"
)

// Split recognizes a single YAML mapping between two unindented delimiter
// lines at the start of the document. The body aliases the original bytes,
// including blank lines, line endings and any later Markdown separators.
func Split(document []byte) (map[string]yaml.Node, []byte) {
	input := bytes.TrimPrefix(document, []byte("\xef\xbb\xbf"))
	if !bytes.HasPrefix(input, []byte("---")) {
		return nil, document
	}
	first, rest, ok := bytes.Cut(input, []byte("\n"))
	if !ok || !delimiter(first) {
		return nil, document
	}
	for cursor := rest; len(cursor) > 0; {
		line, tail, _ := bytes.Cut(cursor, []byte("\n"))
		if delimiter(line) {
			dec := yaml.NewDecoder(bytes.NewReader(rest[:len(rest)-len(cursor)]))
			var fields map[string]yaml.Node
			if dec.Decode(&fields) == nil && fields != nil && dec.Decode(new(yaml.Node)) == io.EOF {
				return fields, tail
			}
			break
		}
		cursor = tail
	}
	return nil, document
}

func delimiter(line []byte) bool {
	return bytes.Equal(bytes.TrimRight(line, " \t\r"), []byte("---"))
}

// Matches requires exactly the two string fields emitted for a Host.
func Matches(document []byte, id, description string) bool {
	fields, _ := Split(document)
	return len(fields) == 2 && matches(fields["name"], id) && matches(fields["description"], description)
}

func matches(node yaml.Node, want string) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" && node.Value == want
}

// Warnings lists ignored fields without echoing untrusted field values.
// Unknown extensions may affect a Host's runtime, so only known inert metadata
// is silently discarded.
func Warnings(document []byte, id, description string) []rule.Warning {
	fields, _ := Split(document)
	var keys []string
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var warnings []rule.Warning
	for _, key := range keys {
		switch key {
		case "name", "description":
			want, source := description, "description"
			if key == "name" {
				want, source = id, "Skill ID"
			}
			if matches(fields[key], want) {
				continue
			}
			warnings = append(warnings, rule.Warning{
				ID:     "SKILL-FRONTMATTER-MISMATCH",
				Detail: fmt.Sprintf("Skill %q frontmatter %s differs from system.json. Using the %s from system.json", id, key, source),
			})
		case "license", "version", "metadata", "compatibility", "author", "authors", "homepage", "repository", "tags", "categories", "title":
			continue
		default:
			warnings = append(warnings, rule.Warning{
				ID:     "SKILL-FRONTMATTER-IGNORED",
				Detail: fmt.Sprintf("Skill %q ignores frontmatter field %q. Declare required permissions and behavior in agent.json", id, key),
			})
		}
	}
	return warnings
}
