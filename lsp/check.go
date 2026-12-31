package lsp

import (
	"io"
	"path/filepath"
	"strings"

	"github.com/taybart/midnight/lint"
	"github.com/taybart/midnight/parse"
	"github.com/taybart/midnight/types"
)

// typeProblems returns what the types say is wrong in a file (see
// types.Problems), except on lines that are ignored.
func (s *Server) typeProblems(f *file) []types.Problem {
	if f.src == nil || f.err != nil || parse.IsDefinitionPath(f.path) {
		return nil
	}
	world := s.world(f.path)
	world.Check = true
	problems := world.File(f.src).Problems()
	if len(problems) == 0 {
		return nil
	}
	ignored := ignoredLines(f.text)
	if ignored[0] {
		return nil
	}
	kept := problems[:0]
	for _, p := range problems {
		if !ignored[lineOf(f.text, p.Start)] {
			kept = append(kept, p)
		}
	}
	return kept
}

func lineOf(text string, offset int) int { return strings.Count(text[:offset], "\n") + 1 }

// ignoredLines returns the lines (from 1) not to report type problems on: ones
// with `midnight-lint: ignore`, or lua-language-server's `---@diagnostic
// disable-line` and `disable-next-line`. 0 is the whole file (`disable`).
func ignoredLines(text string) map[int]bool {
	ignored := map[int]bool{}
	n := 0
	for line := range strings.Lines(text) {
		n++
		if strings.Contains(line, lint.IgnoreComment) {
			ignored[n] = true
		}
		_, tag, ok := strings.Cut(line, "@diagnostic ")
		if !ok || !strings.Contains(line, "---") {
			continue
		}
		switch tag = strings.TrimSpace(tag); {
		case strings.HasPrefix(tag, "disable-next-line"):
			ignored[n+1] = true
		case strings.HasPrefix(tag, "disable-line"):
			ignored[n] = true
		case tag == "disable":
			ignored[0] = true
		}
	}
	return ignored
}

// Checker finds the problems the language server reports, without an editor.
type Checker struct {
	s *Server
}

// Finding is a problem in a file, at a line and column (in bytes, from 1).
type Finding struct {
	Path          string
	Line, Column  int
	Rule, Message string
	IsError       bool
}

// NewChecker returns a Checker for code with these extra globals and definition
// files (see library.go).
func NewChecker(globals, libraries []string, opts parse.MidnightOptions) *Checker {
	s := newServer(io.Discard, io.Discard)
	s.encoding = encodingUTF8
	s.globals, s.libraries, s.opts = globals, libraries, opts
	return &Checker{s}
}

// Check returns the problems in the file at path.
func (c *Checker) Check(path string) ([]Finding, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	c.s.root = projectRoot(path)
	f := c.s.file(path)
	if f == nil {
		return nil, &unreadableError{path}
	}
	var findings []Finding
	for _, d := range c.s.diagnostics(f) {
		findings = append(findings, Finding{
			Path: path, Line: d.Range.Start.Line + 1, Column: d.Range.Start.Character + 1,
			Rule: d.Code, Message: d.Message, IsError: d.Severity == 1,
		})
	}
	return findings, nil
}

type unreadableError struct{ path string }

func (e *unreadableError) Error() string { return "can't read " + e.path }

// projectRoot returns the nearest directory above path with a midnight.json,
// .luarc.json, or .git (like the editor's workspace), or path's.
func projectRoot(path string) string {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		for _, name := range []string{"midnight.json", lint.LuarcName, ".git"} {
			if exists(filepath.Join(dir, name)) {
				return dir
			}
		}
		if dir == filepath.Dir(dir) {
			return filepath.Dir(path)
		}
	}
}
