package lsp

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/taybart/midnight/parse"
	"github.com/taybart/midnight/types"
)

// Completion and hover, from the types package.

type markupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type completionItem struct {
	Label         string            `json:"label"`
	LabelDetails  map[string]string `json:"labelDetails,omitempty"`
	Kind          int               `json:"kind"`
	Detail        string            `json:"detail,omitempty"`
	Documentation *markupContent    `json:"documentation,omitempty"`
	SortText      string            `json:"sortText,omitempty"`
	FilterText    string            `json:"filterText,omitempty"`
	InsertText    string            `json:"insertText,omitempty"`
	TextEdit      *textEdit         `json:"textEdit,omitempty"`
	// Made along with it, somewhere else.
	AdditionalTextEdits []textEdit `json:"additionalTextEdits,omitempty"`
	// Its index in Server.completed.
	Data *int `json:"data,omitempty"`
}

type hoverResult struct {
	Contents markupContent `json:"contents"`
	Range    lspRange      `json:"range"`
}

// CompletionItemKinds
const (
	completionMethod   = 2
	completionFunction = 3
	completionField    = 5
	completionVariable = 6
	completionClass    = 7
	completionType     = 8 // interface
	completionModule   = 9
	completionFolder   = 19
	completionLiteral  = 20 // enum member
)

var completionKinds = map[types.ItemKind]int{
	types.ItemVariable: completionVariable,
	types.ItemFunction: completionFunction,
	types.ItemField:    completionField,
	types.ItemMethod:   completionMethod,
	types.ItemClass:    completionClass,
	types.ItemType:     completionType,
	types.ItemLiteral:  completionLiteral,
}

// world returns the files types are worked out from: the ones that a file
// requires, or gets globals from. It's only good until one of them changes, so
// each request has its own (the files stay parsed, see file).
func (s *Server) world(path string) *types.World {
	source := func(path string) *types.Source {
		if f := s.file(path); f != nil {
			return f.src
		}
		return nil
	}
	globals, declared := map[string]*types.Source{}, map[string]*types.Source{}
	return &types.World{
		Library: s.library(path),
		Type: func(name, from string) *types.Source {
			src, ok := declared[name]
			if !ok {
				src = s.workspaceType(name, from)
				declared[name] = src
			}
			return src
		},
		Resolve: func(module, from string) *types.Source {
			if path := s.resolveModule(module, filepath.Dir(from)); path != "" {
				return source(path)
			}
			return nil
		},
		Global: func(name, from string) *types.Source {
			src, ok := globals[name]
			if !ok {
				if !slices.Contains(s.hostGlobals(from), name) {
					if found := s.workspaceGlobal(name, from); found != nil {
						src = source(found[0].path)
					}
				}
				globals[name] = src
			}
			return src
		},
	}
}

func (s *Server) typed(f *file) *types.File {
	src := f.src
	if src == nil {
		src, _, _ = types.Parse(f.path, "", parse.MidnightOptions{})
	}
	return s.world(f.path).File(src)
}

func (s *Server) hover(p textDocumentPositionParams) any {
	f, offset := s.at(p)
	if f == nil || f.src == nil {
		return nil
	}
	h := s.typed(f).Hover(offset)
	if h == nil {
		return nil
	}
	text := "```midnight\n" + h.Code + "\n```"
	if h.Doc != "" {
		text += "\n\n" + h.Doc
	}
	return hoverResult{
		Contents: markupContent{Kind: "markdown", Value: text},
		Range:    toRange(f.text, h.Start, h.End, s.encoding),
	}
}

// The start of a `require`, with its module's name being written.
var requireAtCursor = regexp.MustCompile(`\brequire\s*\(?\s*['"][\w./-]*$`)

func (s *Server) completion(p textDocumentPositionParams) []completionItem {
	items := []completionItem{}
	f, offset := s.at(p)
	if f == nil || f.src == nil {
		return items
	}
	if requireAtCursor.MatchString(f.text[:offset]) {
		return s.completeModule(f, offset)
	}
	file := s.world(f.path).File(types.ParseAt(f.path, f.text, offset, s.opts))
	s.completed = file.Complete()
	for i, item := range s.completed {
		c := completionItem{
			Label:      item.Name,
			Kind:       completionKinds[item.Kind],
			SortText:   sortText(i),
			InsertText: item.Insert,
		}
		if fn, ok := item.Type.(*types.Func); ok {
			c.Detail = "function " + types.Signature(item.Name, fn)
			c.LabelDetails = map[string]string{"description": shorten(strings.TrimPrefix(types.Signature("", fn), " "))}
		} else if item.Type != nil && item.Kind != types.ItemLiteral {
			c.Detail = item.Type.String()
			c.LabelDetails = map[string]string{"description": shorten(c.Detail)}
		}
		if dot := dotBefore(f.text, offset); item.NeedsColon && dot >= 0 {
			c.AdditionalTextEdits = []textEdit{{Range: toRange(f.text, dot, dot+1, s.encoding), NewText: ":"}}
		}
		if item.File != nil {
			c.Data = &i
		}
		if start := stringStart(f.text, offset); start >= 0 && item.Kind == types.ItemLiteral && !strings.HasPrefix(item.Name, "'") {
			c.TextEdit = &textEdit{Range: toRange(f.text, start, offset, s.encoding), NewText: item.Name}
		}
		items = append(items, c)
	}
	if file.NameAtCursor() {
		for _, name := range s.hostGlobals(f.path) {
			if !slices.ContainsFunc(items, func(c completionItem) bool { return c.Label == name }) {
				items = append(items, completionItem{Label: name, Kind: completionVariable, SortText: sortText(len(items))})
			}
		}
	}
	return items
}

// resolveCompletion adds an item's comment. (They're not sent with the list,
// since `vim.fn.` has half a megabyte of them.)
func (s *Server) resolveCompletion(item completionItem) completionItem {
	if item.Data != nil && *item.Data >= 0 && *item.Data < len(s.completed) {
		if from := s.completed[*item.Data]; from.Name == item.Label {
			if doc := from.Doc(); doc != "" {
				item.Documentation = &markupContent{Kind: "markdown", Value: doc}
			}
		}
	}
	return item
}

func sortText(i int) string {
	return string([]byte{byte('0' + i/1000%10), byte('0' + i/100%10), byte('0' + i/10%10), byte('0' + i%10)})
}

const maxDescription = 40

func shorten(s string) string {
	if r := []rune(s); len(r) > maxDescription {
		return string(r[:maxDescription-3]) + "..."
	}
	return s
}

// stringStart returns the offset after the quote before offset on its line, or
// -1.
func stringStart(text string, offset int) int {
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	if i := strings.LastIndexAny(text[lineStart:offset], `'"`); i >= 0 {
		return lineStart + i + 1
	}
	return -1
}

// completeModule returns the modules that can be required, in the directory
// that's been written so far (`lib.` for ones in lib).
func (s *Server) completeModule(f *file, offset int) []completionItem {
	items := []completionItem{}
	start := stringStart(f.text, offset)
	if start < 0 {
		return items
	}
	seen := map[string]bool{}
	add := func(name string, kind int) {
		if seen[name] {
			return
		}
		seen[name] = true
		items = append(items, completionItem{
			Label: name, Kind: kind, SortText: sortText(len(items)), FilterText: name,
			TextEdit: &textEdit{Range: toRange(f.text, start, offset, s.encoding), NewText: name},
		})
	}

	written := f.text[start:offset]
	prefix := written[:strings.LastIndexAny(written, "./")+1]
	sub := filepath.FromSlash(strings.ReplaceAll(prefix, ".", "/"))
	dir := filepath.Dir(f.path)
	limit := dir // (not everything up to `/`)
	if isIn(dir, s.root) {
		limit = s.root
	}
	s.eachModuleBase(dir, func(base string) bool {
		if !isIn(base, limit) {
			return false
		}
		entries, _ := os.ReadDir(filepath.Join(base, sub))
		for _, entry := range entries {
			name := entry.Name()
			path := filepath.Join(base, sub, name)
			if strings.HasPrefix(name, ".") || path == f.path {
				continue
			}
			if entry.IsDir() {
				if name != "node_modules" && hasModules(path) {
					add(prefix+name, completionFolder)
				}
				continue
			}
			for _, ext := range []string{".d.mn", ".mn", ".midnight", ".lua"} {
				if module, ok := strings.CutSuffix(name, ext); ok && module != "init" && !strings.Contains(module, ".") {
					add(prefix+module, completionModule)
				}
			}
		}
		return true
	})
	for _, name := range types.BuiltinModules() {
		add(name, completionModule)
	}
	return items
}

// isIn checks for path being dir, or in it.
func isIn(path, dir string) bool {
	return dir != "" && (path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator)))
}

// hasModules checks for a module in dir, or in a directory in it.
func hasModules(dir string) bool {
	for _, pattern := range []string{"*", "*/*"} {
		for _, ext := range []string{".mn", ".midnight", ".lua"} {
			if found, _ := filepath.Glob(filepath.Join(dir, pattern+ext)); len(found) > 0 {
				return true
			}
		}
	}
	return false
}

// dotBefore returns where the `.` before the name at offset is, or -1. It's also
// -1 when the field is being set (`pet.speak = ...`), which only `.` can do.
func dotBefore(text string, offset int) int {
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	before := strings.TrimRightFunc(text[:offset], isWord)
	after := strings.TrimLeft(strings.TrimLeftFunc(text[offset:], isWord), " \t")
	if !strings.HasSuffix(before, ".") || strings.HasPrefix(after, "=") && !strings.HasPrefix(after, "==") {
		return -1
	}
	return len(before) - 1
}
