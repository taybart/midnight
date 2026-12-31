package lint

import (
	"regexp"
	"slices"
	"strings"
)

// Ignored is what comments in a file say not to report:
//
//	x() -- midnight-lint: ignore                  (everything on the line)
//	x() ---@diagnostic disable-line: nil          (or only some rules)
//	---@diagnostic disable-next-line: nil, type
//	---@diagnostic disable: unused-local          (in the whole file)
//
// The last three are lua-language-server's, whose names for rules work too.
type Ignored struct {
	lines map[int][]string // rules, by line (0 is the whole file); "" is all of them
}

var ignorePattern = regexp.MustCompile(`---\s*@diagnostic\s+(disable-next-line|disable-line|disable)\b(\s*:\s*([\w-]+(?:\s*,\s*[\w-]+)*))?`)

// What lua-language-server calls the rules.
var luaRules = map[string][]string{
	"need-check-nil":         {"nil"},
	"param-type-mismatch":    {"type", "nil"},
	"assign-type-mismatch":   {"type", "nil"},
	"return-type-mismatch":   {"type", "nil"},
	"cast-local-type":        {"type", "nil"},
	"undefined-field":        {"unknown-field"},
	"inject-field":           {"unknown-field"},
	"missing-fields":         {"missing-field"},
	"missing-parameter":      {"arguments"},
	"redundant-parameter":    {"arguments"},
	"missing-return":         {"return"},
	"missing-return-value":   {"return"},
	"redundant-return-value": {"return"},
	"lowercase-global":       {RuleSetGlobal},
	"redefined-local":        {RuleRedefined, RuleShadow},
	"unreachable-code":       {RuleUnreachable},
}

// Ignores returns what the comments in text ignore.
func Ignores(text string) *Ignored {
	ignored := &Ignored{lines: map[int][]string{}}
	n := 0
	for line := range strings.Lines(text) {
		n++
		if strings.Contains(line, IgnoreComment) {
			ignored.lines[n] = append(ignored.lines[n], "")
		}
		m := ignorePattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at := map[string]int{"disable": 0, "disable-line": n, "disable-next-line": n + 1}[m[1]]
		if m[3] == "" {
			ignored.lines[at] = append(ignored.lines[at], "")
			continue
		}
		for name := range strings.SplitSeq(m[3], ",") {
			name = strings.TrimSpace(name)
			ignored.lines[at] = append(append(ignored.lines[at], name), luaRules[name]...)
		}
	}
	return ignored
}

// Has reports whether rule isn't reported on a line (from 1).
func (i *Ignored) Has(line int, rule string) bool {
	has := func(rules []string) bool { return slices.Contains(rules, "") || slices.Contains(rules, rule) }
	return has(i.lines[0]) || has(i.lines[line])
}

// IgnoreRule returns the edit that ignores rule on a line of text: insert at
// offset. The comment goes on the end of the line, or for isAbove, on a line of
// its own before it.
func IgnoreRule(text string, line int, rule string, isAbove bool) (offset int, insert string) {
	start := 0
	for range line - 1 {
		start += strings.IndexByte(text[start:], '\n') + 1
	}
	content, _, _ := strings.Cut(text[start:], "\n")
	if isAbove {
		indent := content[:len(content)-len(strings.TrimLeft(content, " \t"))]
		return start, indent + "---@diagnostic disable-next-line: " + rule + "\n"
	}
	if m := ignorePattern.FindStringSubmatchIndex(content); m != nil && content[m[2]:m[3]] == "disable-line" && m[6] >= 0 {
		return start + m[7], ", " + rule
	}
	return start + len(strings.TrimRight(content, " \t\r")), " ---@diagnostic disable-line: " + rule
}
