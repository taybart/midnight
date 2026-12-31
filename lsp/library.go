package lsp

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taybart/midnight/lint"
	"github.com/taybart/midnight/parse"
	"github.com/taybart/midnight/types"
)

// Definition files, for what a program gives the Midnight it runs (`vim`, or an
// app's globals), and Lua modules (see types.Library). They come from:
//
//   - `workspace.library` in the nearest .luarc.json
//   - `types.lib` in the nearest midnight.json
//   - the client: `library` in initializationOptions, or in a document's
//     configuration (midnight.nvim gives Neovim's runtime to Neovim code)

// loadedLibrary is a library, and the files it was made of.
type loadedLibrary struct {
	files   []libraryFile
	checked time.Time
	lib     *types.Library
}

type libraryFile struct {
	path, root string
	modTime    time.Time
	open       string // the text of an open document
}

// How long to go without looking for changes to a library.
const libraryCheckInterval = time.Second

// library returns the definitions for the code in path, or nil.
func (s *Server) library(path string) *types.Library {
	roots := append(lint.Libraries(filepath.Dir(path)), s.libraries...)
	if settings := s.settings[path]; settings != nil {
		roots = append(roots, settings.Library...)
	}
	if len(roots) == 0 {
		return nil
	}
	key := strings.Join(roots, "\n")
	old := s.libs[key]
	if old != nil && time.Since(old.checked) < libraryCheckInterval {
		return old.lib
	}
	files := s.libraryFiles(roots)
	if old != nil && slices.Equal(old.files, files) {
		old.checked = time.Now()
		return old.lib
	}

	var sources []types.LibraryFile
	for _, f := range files {
		text := f.open
		if text == "" {
			data, err := os.ReadFile(f.path)
			if err != nil {
				continue
			}
			text = string(data)
		}
		sources = append(sources, types.LibraryFile{Path: f.path, Text: text, Module: moduleName(f.root, f.path)})
	}
	loaded := &loadedLibrary{files: files, checked: time.Now(), lib: types.NewLibrary(sources)}
	s.libs[key] = loaded
	return loaded.lib
}

func (s *Server) libraryFiles(roots []string) []libraryFile {
	var files []libraryFile
	for _, root := range roots {
		// (a root that's missing is skipped, like lua-language-server does)
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".lua") && !parse.IsDefinitionPath(path) {
				return nil
			}
			if len(files) == maxWorkspaceFiles {
				return filepath.SkipAll
			}
			if info, err := os.Stat(path); err == nil {
				files = append(files, libraryFile{path: path, root: root, modTime: info.ModTime(), open: s.docs[path]})
			}
			return nil
		})
	}
	return files
}

// moduleName returns what requires the file at path in a library, ex. `vim.lsp`
// for vim/lsp.lua or vim/lsp/init.lua.
func moduleName(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		rel = filepath.Base(path)
	}
	rel = strings.TrimSuffix(rel, ".lua")
	if parse.IsMidnightPath(rel) {
		rel = strings.TrimSuffix(parse.TrimMidnightExt(rel), ".d")
	}
	rel = strings.TrimSuffix(filepath.ToSlash(rel), "/init")
	return strings.ReplaceAll(rel, "/", ".")
}

// workspaceType finds the file in the workspace with a type declared in
// comments, or returns nil.
func (s *Server) workspaceType(name, from string) *types.Source {
	var found *types.Source
	s.eachWorkspaceFile(from, func(f *file) bool {
		if f.src != nil && slices.Contains(f.src.CommentTypes, name) {
			found = f.src
		}
		return found == nil
	})
	return found
}
