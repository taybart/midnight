package lsp

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodeActions(t *testing.T) {
	const prelude = `type Todo = { id: number, title: string }
local function find(id: number): Todo? { print(id) }
local function need(t: Todo) { print(t) }
local function any(): { a: string }? {}
local t = find(1)
local n: { t: Todo? } = {}
`
	const ignore = "Ignore nil on this line"
	for _, test := range []struct {
		src, title, want string // (the cursor is at `|`)
	}{
		{"print(f|ind(2).title)", "Add `as Todo`", "print((find(2) as Todo).title)"},
		{"print(|t.title)", "Add `as Todo` to `t`", "print((t as Todo).title)"},
		{"print('é', t|.title)", "Add `as Todo`", "print('é', (t as Todo).title)"},
		{"print(n.t|.title)", "Add `as Todo`", "print((n.t as Todo).title)"},
		{"need(|t)", "Add `as Todo`", "need(t as Todo)"},
		{"need(|t && t)", "Add `as Todo`", "need((t && t) as Todo)"},
		{"need(find(|2))", "Add `as Todo` to `find(2)`", "need(find(2) as Todo)"},
		{"print((m || t)|.title)", "", ""},
		{"print(a|ny().a)", "Add `as { a: string }`", "print((any() as { a: string }).a)"},
		{"|  print(t.title)", "Add `as Todo`", "  print((t as Todo).title)"}, // (anywhere on the line)

		{"print(|t.title)", ignore, "print(t.title) ---@diagnostic disable-line: nil"},
		{"print(|t.title) -- why  ", ignore, "print(t.title) -- why ---@diagnostic disable-line: nil  "},
		{"print(|t.title, t.titel) ---@diagnostic disable-line: unknown-field", ignore, "print(t.title, t.titel) ---@diagnostic disable-line: unknown-field, nil"},
		{"  print(|t.title, 'a\n')", ignore, ""},
		{"  print(|t.title, [[a\n]])", ignore, "  ---@diagnostic disable-next-line: nil\n  print(t.title, [[a\n]])"},
		{"print(no|pe)", "Ignore undefined-global on this line", "print(nope) ---@diagnostic disable-line: undefined-global"},
		{"print(|t.titel)", "Ignore unknown-field on this line", "print(t.titel) ---@diagnostic disable-line: unknown-field"},
		{"print(|1)", ignore, ""},
	} {
		text := prelude + test.src
		offset := strings.Index(text[len(prelude):], "|") + len(prelude)
		text = text[:offset] + text[offset+1:]
		path := filepath.Join(t.TempDir(), "main.mn")
		s := newServer(io.Discard, io.Discard)
		s.root, s.encoding = filepath.Dir(path), encodingUTF16
		s.docs[path] = text
		p := codeActionParams{TextDocument: textDocumentIdentifier{URI: pathToURI(path)}, Range: toRange(text, offset, offset, s.encoding)}
		actions := s.codeActions(p)
		i := slices.IndexFunc(actions, func(a codeAction) bool { return strings.HasPrefix(a.Title, test.title) })
		if i < 0 {
			if test.want != "" {
				t.Errorf("%s: no %q in %+v", test.src, test.title, actions)
			}
			continue
		}
		edits := actions[i].Edit.Changes[p.TextDocument.URI]
		for _, e := range slices.Backward(edits) {
			at := toOffset(text, e.Range.Start, s.encoding)
			text = text[:at] + e.NewText + text[at:]
		}
		if got := text[len(prelude):]; got != test.want {
			t.Errorf("%s: %s: got %q, want %q", test.src, test.title, got, test.want)
		}
	}
}
