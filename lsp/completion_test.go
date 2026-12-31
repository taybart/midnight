package lsp

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCompletionAndHover(t *testing.T) {
	root := setup(t)
	main := filepath.Join(root, "main.mn")
	// (`print(x, m.add(` is in the open document)
	after := func(word string) position { return at(t, mainSrc, word, 0, len(word), encodingUTF8) }
	responses := session(t, root, []string{"utf-8"}, []map[string]any{
		request("textDocument/completion", main, after("print(x, m.")),
		request("textDocument/completion", main, after("require('lib.")),
		request("textDocument/completion", main, after("require('")),
		request("textDocument/hover", main, at(t, mainSrc, "greet(", 0, 0, encodingUTF8)),
		request("textDocument/hover", main, position{Line: 3, Character: 5}),
	})

	items := func(id int) (list []completionItem) {
		if err := json.Unmarshal(responses[id], &list); err != nil {
			t.Fatal(err)
		}
		return list
	}
	labels := func(list []completionItem) (names []string) {
		for _, item := range list {
			names = append(names, item.Label)
		}
		return names
	}

	fields := items(1)
	if got := labels(fields); !slices.Equal(got, []string{"add", "greet"}) {
		t.Errorf("fields: got %v", got)
	} else if fields[0].Kind != completionFunction || !strings.HasPrefix(fields[0].Detail, "function add(a: any, b: any)") {
		t.Errorf("fields: got %+v", fields[0])
	}

	modules := items(2)
	if got := labels(modules)[:2]; !slices.Equal(got, []string{"lib.old", "lib.util"}) {
		t.Errorf("modules in lib: got %v", got)
	}
	start := at(t, mainSrc, "lib.", 0, 0, encodingUTF8)
	if edit := modules[0].TextEdit; edit == nil || edit.Range.Start != start || edit.NewText != "lib.old" {
		t.Errorf("modules in lib: got edit %+v", edit)
	}
	if got := labels(items(3)); !slices.Equal(got, []string{"lib", "other", "midnight.markup", "midnight.syntax"}) {
		t.Errorf("modules: got %v", got)
	}

	var h hoverResult
	if err := json.Unmarshal(responses[4], &h); err != nil {
		t.Fatal(err)
	}
	if want := "greet(n: any): string"; !strings.Contains(h.Contents.Value, want) {
		t.Errorf("hover: got %q, want %q in it", h.Contents.Value, want)
	}
	if got := string(responses[5]); got != "null" {
		t.Errorf("hover on nothing: got %s", got)
	}
}

func TestDefinitionOfFieldInAnotherFile(t *testing.T) {
	root := setup(t)
	util := filepath.Join(root, "lib/util.mn")
	text := "type User = { name: string }\nmodule function user(): User {}\nmodule function add() {}\n"
	if err := os.WriteFile(util, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "print(require('lib.util').user().name)\n"
	path := filepath.Join(root, "use.mn")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	responses := session(t, root, []string{"utf-8"}, []map[string]any{
		request("textDocument/definition", path, at(t, src, "name", 0, 0, encodingUTF8)),
	})
	var locs []location
	if err := json.Unmarshal(responses[1], &locs); err != nil || len(locs) != 1 {
		t.Fatalf("got %s", responses[1])
	}
	if uriToPath(locs[0].URI) != util || locs[0].Range.Start != at(t, text, "name", 0, 0, encodingUTF8) {
		t.Errorf("got %+v", locs[0])
	}
}

// A method completed after `.` changes it to `:`.
func TestCompleteMethodAfterDot(t *testing.T) {
	const prelude = `local class Animal {
  name: string
  speak(): string { return self.name }
  static of(name: string): Animal { return Animal.new(name) }
}
local class Dog : Animal {}
local pet = Animal.new('x')
local maybe = pet as Animal?
local dog = Dog.new('x')
local t = { run = (self) -> 1, add = (a) -> a }
`
	for _, test := range []struct {
		src, label string // (the cursor is at `|`)
		want       bool
	}{
		{"pet.|", "speak", true},
		{"pet.sp|", "speak", true},
		{"pet.sp|()", "speak", true},
		{"print('é', pet.sp|)", "speak", true},
		{"dog.|", "speak", true},
		{"maybe.|", "speak", true},
		{"t.|", "run", true},
		{"('a').|", "upper", true},
		{"pet.name.|", "upper", true},
		{"pet.|", "name", false},
		{"pet:|", "speak", false},
		{"pet.sp| = 1", "speak", false},
		{"pet.sp| == 1", "speak", true},
		{"Animal.|", "speak", false},
		{"Animal.|", "of", false},
		{"t.|", "add", false},
		{"string.|", "upper", false},
	} {
		text := prelude + test.src
		offset := strings.Index(text, "|")
		text = text[:offset] + text[offset+1:]
		root := t.TempDir()
		path := filepath.Join(root, "main.mn")
		s := newServer(io.Discard, io.Discard)
		s.root, s.encoding = root, encodingUTF16
		s.docs[path] = text
		items := s.completion(textDocumentPositionParams{
			TextDocument: textDocumentIdentifier{URI: pathToURI(path)},
			Position:     toRange(text, offset, offset, s.encoding).Start,
		})
		i := slices.IndexFunc(items, func(c completionItem) bool { return c.Label == test.label })
		if i < 0 {
			t.Errorf("%s: no %s", test.src, test.label)
			continue
		}
		edits := items[i].AdditionalTextEdits
		if (len(edits) > 0) != test.want {
			t.Errorf("%s: %s: got edits %+v", test.src, test.label, edits)
		} else if test.want {
			dot := strings.LastIndex(text[:offset], ".")
			if want := toRange(text, dot, dot+1, s.encoding); edits[0].Range != want || edits[0].NewText != ":" {
				t.Errorf("%s: %s: got edits %+v, want at %+v", test.src, test.label, edits, want)
			}
		}
	}
}
