package lsp

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/taybart/midnight/parse"
)

func TestChecker(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"midnight.json":  `{ "types": { "lib": ["types"] } }`,
		"types/app.d.mn": "global app: { run: (n: number) -> () } = {}\n",
		"util.mn":        "module function add(a: number, b: number): number { return a + b }\n",
		"main.mn": `local { add } = require('util')
add(1)
app.run('é', 2)
app.run('a') -- midnight-lint: ignore
---@diagnostic disable-next-line: param-type-mismatch
app.run('a')
print(nope)
`,
		"off.mn": "---@diagnostic disable\napp.run('a')\n",
		"bad.mn": "local = 1\n",
	})
	c := NewChecker(nil, nil, parse.MidnightOptions{})
	for name, want := range map[string][]string{
		"main.mn": {"undefined-global 7:1", "arguments 2:1", "type 3:9", "arguments 3:15"},
		"off.mn":  nil,
		"bad.mn":  {"syntax 1:1"},
	} {
		findings, err := c.Check(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range findings {
			got = append(got, f.Rule+" "+strconv.Itoa(f.Line)+":"+strconv.Itoa(f.Column))
		}
		if !equal([][]string{got}, [][]string{want}) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	if _, err := c.Check(filepath.Join(root, "missing.mn")); err == nil {
		t.Error("a missing file: no error")
	}
}
