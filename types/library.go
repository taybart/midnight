package types

import (
	"regexp"
	"slices"
	"strings"

	"github.com/taybart/midnight/parse"
)

// Library is the definition files for what a program running Midnight gives it
// (`vim`, or an app's own globals), and Lua modules: `---@meta` files like
// lua-language-server's, or `.d.mn` ones. Their globals and types can be used in
// every file.
//
// There can be a lot of it (Neovim's is 3.5 MB), so a file is only parsed when
// something in it is needed, and what's worked out is kept for as long as the
// files don't change.
type Library struct {
	world   *World
	files   map[string]*libraryFile // by path
	globals map[string][]*libraryFile
	defines map[string][]string // the globals each file defines, by path
	types   map[string][]*libraryFile

	names   []string // of globals, sorted
	members map[string]*Member
	classes map[string]*Table
}

// LibraryFile is a file of a library. Module is what requires it, or "".
type LibraryFile struct {
	Path, Text, Module string
}

type libraryFile struct {
	LibraryFile
	src *Source
}

// NewLibrary returns the library made of files.
func NewLibrary(files []LibraryFile) *Library {
	l := &Library{
		files:   map[string]*libraryFile{},
		globals: map[string][]*libraryFile{},
		types:   map[string][]*libraryFile{},
		defines: map[string][]string{},
		members: map[string]*Member{},
		classes: map[string]*Table{},
	}
	modules := map[string]*libraryFile{}
	for _, file := range files {
		if l.files[file.Path] != nil {
			continue
		}
		f := &libraryFile{LibraryFile: file}
		l.files[file.Path] = f
		if file.Module != "" && modules[file.Module] == nil {
			modules[file.Module] = f
		}
		globals, types := f.names()
		for _, name := range globals {
			l.globals[name] = append(l.globals[name], f)
			l.defines[f.Path] = append(l.defines[f.Path], name)
		}
		for _, name := range types {
			l.types[name] = append(l.types[name], f)
		}
	}
	for name := range l.globals {
		l.names = append(l.names, name)
	}
	slices.Sort(l.names)
	l.world = &World{Library: l, Resolve: func(module, _ string) *Source {
		if f := modules[strings.ReplaceAll(module, "/", ".")]; f != nil {
			return f.source()
		}
		return nil
	}}
	return l
}

// Globals returns the names of the globals it defines.
func (l *Library) Globals() []string { return l.names }

func (f *libraryFile) source() *Source {
	if f.src == nil {
		if parse.IsMidnightPath(f.Path) {
			f.src, _, _ = Parse(f.Path, f.Text, parse.MidnightOptions{})
		} else {
			f.src, _ = ParseLua(f.Path, f.Text)
		}
	}
	return f.src
}

var (
	luaTypePattern   = regexp.MustCompile(`(?m)^[ \t]*---[ \t]*@(?:class|alias|enum)[ \t]+(?:\([\w, ]*\)[ \t]*)?([\w.]*\w)`)
	luaGlobalPattern = regexp.MustCompile(`(?m)^(?:function[ \t]+)?([A-Za-z_]\w*)(?:[.:][\w.:]+)?[ \t]*(?:=[^=]|\()`)
	luaLocalPattern  = regexp.MustCompile(`(?m)^local[ \t]+(?:function[ \t]+)?([\w, \t]+)(.*)`)
)

// names returns the globals and types a file defines. For Lua, it only looks at
// the text, which is a lot faster than parsing it.
func (f *libraryFile) names() (globals, types []string) {
	add := func(names *[]string, name string) {
		if !slices.Contains(*names, name) {
			*names = append(*names, name)
		}
	}
	if parse.IsMidnightPath(f.Path) {
		src := f.source()
		for _, d := range src.Symbols.Decls {
			if d.Scope == "global" {
				add(&globals, d.Name)
			}
		}
		for _, span := range src.Types.Spans {
			if span.Name != "" {
				add(&types, span.Name)
			}
		}
		return globals, types
	}
	for _, m := range luaTypePattern.FindAllStringSubmatch(f.Text, -1) {
		types = append(types, m[1])
	}
	slices.Sort(types)
	types = slices.Compact(types)

	locals := map[string]bool{}
	for _, m := range luaLocalPattern.FindAllStringSubmatch(f.Text, -1) {
		for name := range strings.SplitSeq(m[1], ",") {
			name = strings.TrimSpace(name)
			value := strings.TrimLeft(m[2], "= \t")
			if !strings.HasPrefix(value, name) && !strings.HasPrefix(value, "assert("+name) { // (not `local vim = vim`)
				locals[name] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, m := range luaGlobalPattern.FindAllStringSubmatchIndex(f.Text, -1) {
		name := f.Text[m[2]:m[3]]
		// (a call isn't a definition: `error('Cannot require a meta file')`)
		isFunction := strings.HasPrefix(f.Text[m[0]:m[1]], "function")
		if seen[name] || locals[name] || !isFunction && f.Text[m[1]-1] == '(' || name == "return" || name == "_G" || name == "_ENV" {
			continue
		}
		seen[name] = true
		globals = append(globals, name)
	}
	return globals, types
}

func (l *Library) module(name string) *File {
	if src := l.world.Resolve(name, ""); src != nil {
		return l.world.File(src)
	}
	return nil
}

func (l *Library) filesWithType(name string) []*File {
	var files []*File
	for _, f := range l.types[name] {
		files = append(files, l.world.File(f.source()))
	}
	return files
}

func (l *Library) typeNames() []string {
	names := make([]string, 0, len(l.types))
	for name := range l.types {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (l *Library) allGlobals() map[string]*Member {
	for _, name := range l.names {
		l.global(name)
	}
	return l.members
}

// global returns a global of the library, or nil. Every file that adds
// something to it is used.
func (l *Library) global(name string) *Member {
	if m, ok := l.members[name]; ok {
		return m
	}
	defining := l.globals[name]
	if len(defining) == 0 {
		return nil
	}

	w := l.world
	w.building++
	defer func() { w.building-- }()
	table := &Table{inferred: true, world: w}
	m := &Member{Name: name, value: lazy{world: w, eval: func() Type { return table }}}
	l.members[name] = m

	var added []*File
	for _, def := range defining {
		src := def.source()
		if w.files[src.Path] == nil {
			added = append(added, w.newFile(src))
		}
	}
	for _, def := range defining {
		f := w.files[def.source().Path]
		if own := f.globals[name]; own != nil {
			l.members[name] = own
			w.step++
			break
		}
	}
	// (`vim.api = {}` before `function vim.api.f()`, in whichever files)
	for depth := 1; depth <= maxFieldDepth; depth++ {
		for _, f := range added {
			for _, a := range f.info.Assigns {
				if min(fieldDepth(a.Target), maxFieldDepth) == depth {
					f.assignField(a)
				}
			}
		}
	}
	for _, f := range added {
		f.insertItems()
	}
	return l.members[name]
}
