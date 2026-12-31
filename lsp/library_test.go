package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Definition files from a .luarc.json, a midnight.json, and comments in other
// files, all used by one.
func TestLibraries(t *testing.T) {
	root := setup(t)
	// (nothing after a syntax error is known, so that's last)
	const src = `local user = app.user('a')
---@param u Shared
local f = (u) -> u.size
print(user.name, origin.x, require('native').speed, app.)
`
	writeFiles(t, root, map[string]string{
		".luarc.json":    `{ "workspace.library": ["defs"] }`,
		"midnight.json":  `{ "types": { "lib": ["types/app.d.mn"] } }`,
		"defs/app.lua":   "---@meta\n---@class User\n---@field name string -- what to call them\n\napp = {}\n--- Finds someone.\n---@param id string\n---@return User\nfunction app.user(id) end\n",
		"types/app.d.mn": "global origin: { x: number } = {}\n",
		"native.d.mn":    "module speed: number = 0\n",
		"native.lua":     "return {}\n",
		"shared.mn":      "---@class Shared\n---@field size number\n",
		// (a build directory's files aren't part of the workspace)
		"target/CACHEDIR.TAG": "",
		"target/a.mn":         "global built = 1\n",
		"use.mn":              src,
	})
	use := filepath.Join(root, "use.mn")
	responses := session(t, root, []string{"utf-8"}, []map[string]any{
		request("textDocument/hover", use, at(t, src, "name", 0, 0, encodingUTF8)),
		request("textDocument/hover", use, at(t, src, ".x", 0, 1, encodingUTF8)),
		request("textDocument/hover", use, at(t, src, "speed", 0, 0, encodingUTF8)),
		request("textDocument/hover", use, at(t, src, "size", 0, 0, encodingUTF8)),
		request("textDocument/definition", use, at(t, src, "name", 0, 0, encodingUTF8)),
		request("textDocument/completion", use, at(t, src, "app.)", 0, 4, encodingUTF8)),
		{"method": "completionItem/resolve", "params": map[string]any{"label": "user", "kind": 3, "data": 0}},
	})
	for id, want := range map[int]string{
		1: "name: string\\n```\\n\\nwhat to call them",
		2: "x: number",
		3: "speed: number",
		4: "size: number",
		5: "defs/app.lua",
		6: `"label":"user"`,
		7: "Finds someone.",
	} {
		if got := string(responses[id]); !strings.Contains(got, want) {
			t.Errorf("%d: got %s, want %q in it", id, got, want)
		}
	}
	if strings.Contains(string(responses[6]), "Finds someone.") {
		t.Error("completion: sent the comment with the list")
	}

	s := &Server{root: root}
	for _, path := range s.workspaceFiles() {
		if strings.Contains(path, "target") {
			t.Errorf("workspace files: got %s", path)
		}
	}
}

// The client's library gives a document types and globals.
func TestLibraryFromConfiguration(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"runtime/vim/_meta.lua": "---@meta\nvim.api = {}\n"})
	path := filepath.Join(root, "a.mn")
	frames := run(t,
		initialize(root, true, []any{}),
		didOpen(path, "print(vim.api, nope)\n"),
		map[string]any{"id": 1, "result": []any{map[string]any{"library": []string{filepath.Join(root, "runtime")}}}},
	)
	var messages []string
	for _, f := range frames {
		if f["method"] == "textDocument/publishDiagnostics" {
			data, _ := json.Marshal(f["params"])
			messages = append(messages, string(data))
		}
	}
	if len(messages) != 1 || strings.Contains(messages[0], "vim") || !strings.Contains(messages[0], "nope") {
		t.Errorf("got %v", messages)
	}
}

func TestModuleName(t *testing.T) {
	for path, want := range map[string]string{
		"/lib/vim/lsp.lua": "vim.lsp", "/lib/vim/ui/init.lua": "vim.ui", "/lib/a.d.mn": "a", "/lib": "lib",
	} {
		if got := moduleName("/lib", path); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}
