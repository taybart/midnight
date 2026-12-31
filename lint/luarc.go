package lint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// LuarcName is the lua-language-server config file read for globals.
const LuarcName = ".luarc.json"

// FindLuarc returns the nearest .luarc.json in dir or its parents, or "" if
// there is none.
func FindLuarc(dir string) string { return findUp(dir, LuarcName) }

// findUp returns the nearest file called name in dir or its parents, or "".
func findUp(dir, name string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// LuarcGlobals returns the globals a .luarc.json makes available, the way
// lua-language-server sees them:
//   - `diagnostics.globals`: names listed directly
//   - `workspace.library`: *.lua files (or directories of them), whose
//     top-level global assignments and functions are definitions (ex. a
//     `---@meta` file w/ `harmony = {}`)
//
// Both the flat ("workspace.library") and nested ({"workspace": {"library"}})
// spellings are read. Library paths are relative to the .luarc.json, missing
// ones are skipped (lua-language-server does the same).
func LuarcGlobals(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := parseJSONC(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	config, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: expected an object", path)
	}

	globals := stringList(luarcSetting(config, "diagnostics", "globals"))
	for _, lib := range libraryPaths(filepath.Dir(path), stringList(luarcSetting(config, "workspace", "library"))) {
		names, err := libraryGlobals(lib)
		if err != nil {
			return nil, err
		}
		globals = append(globals, names...)
	}
	return globals, nil
}

// libraryPaths returns the paths of libraries listed in a config file in base.
func libraryPaths(base string, libs []string) []string {
	var paths []string
	for _, lib := range libs {
		if strings.Contains(lib, "${") {
			continue // lua-language-server variables (ex. ${3rd})
		}
		if rest, ok := strings.CutPrefix(lib, "~/"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				lib = filepath.Join(home, rest)
			}
		}
		if !filepath.IsAbs(lib) {
			lib = filepath.Join(base, lib)
		}
		paths = append(paths, lib)
	}
	return paths
}

// Libraries returns the files and directories of definitions for the code in
// dir: the nearest .luarc.json's `workspace.library`, and the nearest
// midnight.json's `types.lib`.
func Libraries(dir string) []string {
	var paths []string
	if path := FindLuarc(dir); path != "" {
		if config := readConfig(path); config != nil {
			paths = libraryPaths(filepath.Dir(path), stringList(luarcSetting(config, "workspace", "library")))
		}
	}
	return append(paths, projectLibraries(dir)...)
}

func projectLibraries(dir string) []string {
	path := findUp(dir, "midnight.json")
	if path == "" {
		return nil
	}
	types, _ := readConfig(path)["types"].(map[string]any)
	return libraryPaths(filepath.Dir(path), stringList(types["lib"]))
}

// ProjectGlobals returns the globals that the libraries in the midnight.json
// nearest dir define.
func ProjectGlobals(dir string) ([]string, error) {
	var globals []string
	for _, lib := range projectLibraries(dir) {
		names, err := libraryGlobals(lib)
		if err != nil {
			return nil, err
		}
		globals = append(globals, names...)
	}
	return globals, nil
}

// readConfig returns the object in a JSON file, or nil.
func readConfig(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := parseJSONC(data)
	if err != nil {
		return nil
	}
	config, _ := v.(map[string]any)
	return config
}

// luarcSetting looks up "section.key", flat or nested.
func luarcSetting(config map[string]any, section, key string) any {
	if v, ok := config[section+"."+key]; ok {
		return v
	}
	if nested, ok := config[section].(map[string]any); ok {
		return nested[key]
	}
	return nil
}

func stringList(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, item := range list {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// libraryGlobals reads the definitions in a .lua or .d.mn file, or a directory of
// them.
func libraryGlobals(root string) ([]string, error) {
	info, err := os.Stat(root)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return fileGlobals(root)
	}

	var globals []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".lua") && !parse.IsDefinitionPath(path) {
			return nil
		}
		names, err := fileGlobals(path)
		globals = append(globals, names...)
		return err
	})
	return globals, err
}

func fileGlobals(path string) ([]string, error) {
	if parse.IsMidnightPath(path) {
		return midnightGlobals(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	chunk, err := parse.Parse(f, path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return DefinedGlobals(chunk), nil
}

func midnightGlobals(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	syms := &parse.Symbols{}
	if _, err := parse.ParseMidnightWithOptions(f, path, parse.MidnightOptions{Symbols: syms}); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var globals []string
	for _, d := range syms.Decls {
		if d.Scope == "global" {
			globals = append(globals, d.Name)
		}
	}
	return globals, nil
}

// DefinedGlobals returns the globals a chunk defines at its top level:
// `name = ...` and `function name() end` (not fields, ex. `function a.b()`),
// skipping names declared local first.
func DefinedGlobals(chunk []ast.Stmt) []string {
	locals := map[string]bool{}
	seen := map[string]bool{}
	var globals []string
	add := func(expr ast.Expr) {
		ident, ok := expr.(*ast.IdentExpr)
		if ok && !locals[ident.Value] && !seen[ident.Value] {
			seen[ident.Value] = true
			globals = append(globals, ident.Value)
		}
	}

	for _, stmt := range chunk {
		switch st := stmt.(type) {
		case *ast.LocalAssignStmt:
			for _, name := range st.Names {
				locals[name] = true
			}
		case *ast.AssignStmt:
			for _, lhs := range st.Lhs {
				add(lhs)
			}
		case *ast.FuncDefStmt:
			if st.Name.Receiver == nil {
				add(st.Name.Func)
			}
		}
	}
	return globals
}
