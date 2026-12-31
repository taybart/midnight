package lua

import (
	"os"
	"strings"
	"testing"
)

// Compares what snippets give to LuaJIT's answers, see testdata/lua/cases.txt.
func TestLuaCases(t *testing.T) {
	data, err := os.ReadFile("testdata/lua/cases.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("testdata/lua"); err != nil { // (for in.txt)
		t.Fatal(err)
	}
	defer os.Chdir("../..")

	L := NewState()
	defer L.Close()
	runner, err := L.LoadFile("run.lua")
	if err != nil {
		t.Fatal(err)
	}
	if err := L.CallByParam(P{Fn: runner, NRet: 1, Protect: true}, LNil, LTrue); err != nil {
		t.Fatal(err)
	}
	run := L.Get(-1)
	L.Pop(1)

	code := []string{}
	ours, differs := "", false
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			code, differs = nil, false
			continue
		}
		if answer, ok := strings.CutPrefix(line, "--! "); ok {
			ours, _, differs = strings.Cut(answer, " because ")
			if !differs {
				t.Errorf("cases.txt:%d: no reason for the difference", i+1)
			}
			continue
		}
		want, ok := strings.CutPrefix(line, "--> ")
		if !ok {
			if !strings.HasPrefix(line, "--") {
				code = append(code, line)
			}
			continue
		}
		source := strings.Join(code, "\n")
		if err := L.CallByParam(P{Fn: run, NRet: 1, Protect: true}, LString(source)); err != nil {
			t.Errorf("cases.txt:%d: %s\n%v", i+1, source, err)
			continue
		}
		got := L.Get(-1).String()
		L.Pop(1)
		switch {
		case differs && got == want:
			t.Errorf("cases.txt:%d: %s\nis the same as LuaJIT now: remove the difference", i+1, source)
		case differs && got != ours:
			t.Errorf("cases.txt:%d: %s\n got: %s\nwant: %s", i+1, source, got, ours)
		case !differs && got != want:
			t.Errorf("cases.txt:%d: %s\n   got: %s\nLuaJIT: %s", i+1, source, got, want)
		}
	}
}
