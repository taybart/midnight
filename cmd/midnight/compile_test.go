package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const headerTestSource = "local x = 1\n\nprint(x)\n"

func TestCompileHeader(t *testing.T) {
	tests := []struct {
		name    string
		project bool
		args    []string
		out     string // compiled file, relative to the temp dir
		header  string // expected source in the header ("": none)
	}{
		{"project", true, nil, "lua/foo/init.lua", "src/foo/init.mn"},
		{"project, from a file", true, []string{"-project", "src/foo/init.mn"}, "lua/foo/init.lua", "src/foo/init.mn"},
		{"project, -header=false", true, []string{"-header=false"}, "lua/foo/init.lua", ""},
		{"project, -o", true, []string{"-o", "out", "src"}, "out/foo/init.lua", ""},
		{"next to the source", false, []string{"src"}, "src/foo/init.lua", ""},
		{"-o", false, []string{"-o", "out", "src"}, "out/foo/init.lua", ""},
		{"-header", false, []string{"-header", "-o", "out", "src"}, "out/foo/init.lua", "../../src/foo/init.mn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			writeTestFile(t, "src/foo/init.mn", headerTestSource)
			if tt.project {
				writeTestFile(t, "midnight.json", `{ "compile": { "src": "src", "out": "lua" } }`)
			}
			if code := compileCommand(tt.args); code != 0 {
				t.Fatalf("compile exited %d", code)
			}
			got := readTestFile(t, tt.out)
			first := strings.SplitN(got, "\n", 2)[0]
			if tt.header == "" {
				if strings.HasPrefix(first, "--[") {
					t.Fatalf("unexpected header: %q", first)
				}
			} else if want := sourceHeader(tt.header); !strings.HasPrefix(first, want) {
				t.Fatalf("first line %q, want prefix %q", first, want)
			}
			// the header doesn't move code off its source line
			lines := strings.Split(got, "\n")
			if !strings.HasSuffix(lines[0], "local x = 1") || lines[2] != "print(x)" {
				t.Fatalf("lines moved:\n%s", got)
			}
			if !isCompiledFile(tt.out) {
				t.Fatal("not recognized as compiled")
			}
		})
	}
}

func TestSourceHeaderEscapesBrackets(t *testing.T) {
	h := sourceHeader("a]]b.mn")
	if !strings.HasPrefix(h, "--[=[ ") || !strings.HasSuffix(h, " ]=] ") {
		t.Fatalf("got %q", h)
	}
}
