package lua

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinesOfMissingFile(t *testing.T) {
	L := NewState()
	defer L.Close()
	L.SetGlobal("path", LString(filepath.Join(t.TempDir(), "missing.txt")))
	err := L.DoString(`for line in io.lines(path) do end`)
	if err == nil || !strings.Contains(err.Error(), "missing.txt") {
		t.Errorf("got %v, want an error with the path", err)
	}
}

func TestLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lines.txt")
	long := strings.Repeat("x", 10000)
	if err := os.WriteFile(path, []byte(long+"\n\nb\r\nlast"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, lines := range map[string]string{
		"io.lines":   `io.lines(path)`,
		"file:lines": `assert(io.open(path)):lines()`,
	} {
		L := NewState()
		L.SetGlobal("path", LString(path))
		L.SetGlobal("long", LString(long))
		err := L.DoString(`
			local got = {}
			for line in ` + lines + ` do got[#got + 1] = line end
			assert(#got == 4, #got .. ' lines')
			assert(got[1] == long, 'the long line is ' .. #got[1])
			assert(got[2] == '' and got[3] == 'b' and got[4] == 'last')
		`)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		L.Close()
	}
}
