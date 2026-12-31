package lsp

import (
	"slices"
	"strings"

	"github.com/taybart/midnight/lint"
	"github.com/taybart/midnight/parse"
)

// Code actions for problems: say what the value is (`as Todo`), or ignore it.

type codeActionParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
	Range        lspRange               `json:"range"`
	Context      struct {
		Only []string `json:"only"`
	} `json:"context"`
}

type codeAction struct {
	Title       string        `json:"title"`
	Kind        string        `json:"kind"`
	Diagnostics []diagnostic  `json:"diagnostics"`
	Edit        workspaceEdit `json:"edit"`
}

type workspaceEdit struct {
	Changes map[string][]textEdit `json:"changes"`
}

// insertion is text to add at an offset.
type insertion struct {
	at   int
	text string
}

// codeActions returns what can be done about the problems on the lines of a
// range, the ones in the range first.
func (s *Server) codeActions(p codeActionParams) []codeAction {
	actions := []codeAction{}
	isWanted := func(kind string) bool { return kind == "" || kind == "quickfix" }
	f := s.file(uriToPath(p.TextDocument.URI))
	if f == nil || f.err != nil || len(p.Context.Only) > 0 && !slices.ContainsFunc(p.Context.Only, isWanted) {
		return actions
	}
	add := func(title string, d diagnostic, edits []insertion) {
		action := codeAction{Title: title, Kind: "quickfix", Diagnostics: []diagnostic{d}}
		var changes []textEdit
		for _, e := range edits {
			changes = append(changes, textEdit{Range: toRange(f.text, e.at, e.at, s.encoding), NewText: e.text})
		}
		action.Edit.Changes = map[string][]textEdit{p.TextDocument.URI: changes}
		actions = append(actions, action)
	}

	all := s.diagnostics(f)
	var problems []diagnostic
	for _, d := range all {
		if d.Range.Start.Line <= p.Range.End.Line && d.Range.End.Line >= p.Range.Start.Line {
			problems = append(problems, d)
		}
	}
	isAt := func(d diagnostic) bool {
		return !before(p.Range.End, d.Range.Start) && !before(d.Range.End, p.Range.Start)
	}
	slices.SortStableFunc(problems, func(a, b diagnostic) int {
		switch {
		case isAt(a) == isAt(b):
			return 0
		case isAt(a):
			return -1
		}
		return 1
	})

	for _, d := range problems {
		if d.cast == nil {
			continue
		}
		edits := []insertion{{d.cast.Start, d.cast.Before}, {d.cast.End, d.cast.After}}
		if d.cast.Before == "" {
			edits = edits[1:]
		}
		if s.isFixed(f, d, len(all), edits, false) {
			value := strings.Join(strings.Fields(f.text[d.cast.Start:d.cast.End]), " ")
			add("Add `as "+shorten(d.cast.Type)+"` to `"+shorten(value)+"`", d, edits)
		}
	}
	type ignore struct {
		line int
		rule string
	}
	done := map[ignore]bool{}
	for _, d := range problems {
		key := ignore{d.Range.Start.Line + 1, d.Code}
		if done[key] {
			continue
		}
		done[key] = true
		for _, isAbove := range []bool{false, true} { // (a line can end in a string)
			at, text := lint.IgnoreRule(f.text, key.line, key.rule, isAbove)
			if edits := []insertion{{at, text}}; s.isFixed(f, d, len(all), edits, true) {
				add("Ignore "+d.Code+" on this line", d, edits)
				break
			}
		}
	}
	return actions
}

func before(a, b position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

// isFixed checks that edits leave a file with fewer problems than it had, and
// that what they add is what it's meant to be: a comment, or types that exist.
func (s *Server) isFixed(f *file, d diagnostic, problems int, edits []insertion, isComment bool) bool {
	text, last := "", 0
	for _, e := range edits {
		text += f.text[last:e.at] + e.text
		last = e.at
	}
	added := insertion{len(text), edits[len(edits)-1].text}
	added.at -= len(added.text)
	text += f.text[last:]

	fixed := s.parse(f.path, text)
	if fixed.err != nil || len(s.diagnostics(fixed)) >= problems {
		return false
	}
	if !isComment {
		return s.typed(fixed).HasTypes(added.at, added.at+len(added.text))
	}
	spans, err := parse.MidnightHighlight(text)
	at := added.at + strings.Index(added.text, d.Code)
	return err == nil && slices.ContainsFunc(spans, func(h parse.HighlightSpan) bool {
		return h.Kind == parse.HlComment && h.Start <= at && at < h.End
	})
}
