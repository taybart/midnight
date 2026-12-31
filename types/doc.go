package types

import "strings"

// Doc returns the comment on an item, or "".
func (i Item) Doc() string { return i.File.doc(i.Start) }

// doc returns the comment for the name at offset: the lines right above it, or
// what's after it on its line. For a name declared in a `---@` comment, it's
// what that says.
func (f *File) doc(offset int) string {
	if f == nil || offset > len(f.Text) {
		return ""
	}
	start := strings.LastIndexByte(f.Text[:offset], '\n') + 1
	line, _, _ := strings.Cut(f.Text[start:], "\n")
	above := f.commentsAbove(start)
	if tag, _, ok := commentTag(strings.TrimSpace(line)); ok {
		return tagDoc(tag, above)
	}

	// what's before the first tag, or if there's nothing, anywhere
	var before, all, tags []string
	for _, line := range above {
		if tag, _, ok := commentTag(line); ok {
			if text := describedTag(tag); text != "" {
				tags = append(tags, text)
			}
			if before == nil {
				before = append([]string{}, all...)
			}
			continue
		}
		all = append(all, commentText(line))
	}
	if strings.TrimSpace(strings.Join(before, "")) != "" {
		all = before
	}
	doc := strings.TrimSpace(strings.Join(all, "\n"))
	if len(tags) > 0 {
		doc = strings.TrimSpace(doc + "\n\n" + strings.Join(tags, "\n"))
	}
	if doc != "" {
		return doc
	}
	line, _, _ = strings.Cut(f.Text[offset:], "\n")
	return trailingComment(line)
}

// commentsAbove returns the lines of comments right above the line at start.
func (f *File) commentsAbove(start int) []string {
	first := start
	for first > 0 {
		prev := strings.LastIndexByte(f.Text[:first-1], '\n') + 1
		line := strings.TrimSpace(f.Text[prev:first])
		if !strings.HasPrefix(line, "--") || strings.HasPrefix(line, "--[") {
			break
		}
		first = prev
	}
	if first == start {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(f.Text[first:start], "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	return lines
}

func commentText(line string) string {
	return strings.TrimPrefix(strings.TrimLeft(line, "-"), " ")
}

// tagDoc returns the comment of a tag that declares something, given the
// comments above it.
func tagDoc(tag string, above []string) string {
	first := len(above)
	for first > 0 {
		if _, _, ok := commentTag(above[first-1]); ok {
			break
		}
		first--
	}
	var lines []string
	for _, line := range above[first:] {
		lines = append(lines, commentText(line))
	}
	if strings.HasPrefix(tag, "@field") {
		p := &commentType{s: tag, i: len("@field")}
		if _, ok := p.field(); ok {
			lines = append(lines, p.rest())
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// describedTag returns a `@param` or `@return` as text, when it has a
// description.
func describedTag(tag string) string {
	p := &commentType{s: tag, i: 1}
	switch p.word() {
	case "param":
		p.accept("...")
		name := p.word()
		p.accept("?")
		p.typ(false)
		if text := p.rest(); text != "" && name != "" {
			return "- `" + name + "`: " + text
		}
	case "return":
		p.typ(false)
		if text := p.rest(); text != "" {
			return "- returns " + text
		}
	}
	return ""
}

func trailingComment(line string) string {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case strings.HasPrefix(line[i:], "--"):
			text := strings.TrimSpace(strings.TrimLeft(line[i:], "-"))
			if strings.HasPrefix(text, "@") {
				return ""
			}
			return text
		}
	}
	return ""
}
