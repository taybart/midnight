package lua

import (
	"os"
	"testing"
	"testing/fstest"
	"time"
)

// useFS sets the fs for a test, which runs in an empty working directory
func useFS(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	fsys := fstest.MapFS{}
	for name, src := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(src), Mode: 0o644}
	}
	SetFS(fsys)
	t.Cleanup(func() { SetFS(nil) })
}

func runLua(t *testing.T, src string) {
	t.Helper()
	L := NewState()
	defer L.Close()
	if err := L.DoString(src); err != nil {
		t.Fatal(err)
	}
}

func onDisk(t *testing.T, name, src string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFSLoad(t *testing.T) {
	useFS(t, map[string]string{
		"both.lua":       "return 'packed'",
		"pages/home.mn":  "local b = require('pages.title')\nreturn { title = b }",
		"pages/title.mn": "return 'home'",
		"run.lua":        "#!/usr/bin/env lua\nreturn 7",
		"empty.lua":      "",
	})
	onDisk(t, "both.lua", "return 'disk'")
	onDisk(t, "disk.lua", "return 'disk'")
	runLua(t, `
		assert(require('both') == 'packed')
		assert(require('disk') == 'disk')
		assert(require('pages.home').title == 'home')
		assert(dofile('run.lua') == 7)
		assert(dofile('./pages/../both.lua') == 'packed')
		assert(loadfile('both.lua')() == 'packed')
		assert(loadfile('disk.lua')() == 'disk')
		assert(dofile('empty.lua') == nil)
		assert(loadfile('missing.lua') == nil)
		assert(not pcall(require, 'missing'))
	`)
}

func TestFSRead(t *testing.T) {
	useFS(t, map[string]string{"posts/a.md": "one\ntwo\nthree"})
	onDisk(t, "disk.txt", "disk")
	runLua(t, `
		local f = assert(io.open('posts/a.md'))
		assert(io.type(f) == 'file')
		assert(f:read() == 'one')
		assert(f:seek() == 4) -- (not where the read buffer got to)
		assert(f:read('*a') == 'two\nthree')
		assert(f:seek('set', 4) == 4)
		assert(f:read(3) == 'two')
		assert(f:seek('end') == 13)
		assert(f:write('x') == nil)
		assert(f:close())
		assert(io.type(f) == 'closed file')

		local n = 0
		for line in io.lines('./posts/a.md') do n = n + #line end
		assert(n == 11)
		io.input('posts/a.md')
		assert(io.read('*l') == 'one')

		assert(io.open('disk.txt'):read('*a') == 'disk')
		assert(io.open('missing.txt') == nil)
	`)
}

func TestFSWrite(t *testing.T) {
	useFS(t, map[string]string{"packed.txt": "packed"})
	runLua(t, `
		for _, mode in ipairs({ 'w', 'a', 'r+', 'w+', 'a+' }) do
			local f, err = io.open('./packed.txt', mode)
			assert(f == nil and err:find('packed.txt', 1, true) and err:find("can't be changed", 1, true), err)
		end
		assert(not pcall(io.output, 'packed.txt'))
		assert(os.remove('packed.txt') == nil)

		-- other paths are written to disk
		local f = assert(io.open('new.txt', 'w'))
		f:write('new')
		f:close()
		assert(io.open('new.txt'):read('*a') == 'new')
		assert(os.rename('new.txt', 'packed.txt') == nil)
		assert(os.rename('packed.txt', 'other.txt') == nil)
		assert(os.rename('new.txt', 'moved.txt'))
	`)
	if _, err := os.Stat("packed.txt"); err == nil {
		t.Error("packed.txt was written to disk")
	}
	if src, _ := os.ReadFile("moved.txt"); string(src) != "new" {
		t.Errorf("moved.txt is %q", src)
	}
}

// the disk's stat cache doesn't hide the fs's files, and code compiled from one
// fs isn't used for the next
func TestFSChange(t *testing.T) {
	defer func(ttl time.Duration) { StatCacheTTL = ttl }(StatCacheTTL)
	StatCacheTTL = time.Minute
	useFS(t, nil)
	runLua(t, `assert(not pcall(require, 'm'))`)
	SetFS(fstest.MapFS{"m.lua": {Data: []byte("return 1")}})
	runLua(t, `assert(require('m') == 1)`)
	SetFS(fstest.MapFS{"m.lua": {Data: []byte("return 2")}})
	runLua(t, `assert(require('m') == 2)`)
	SetFS(nil)
	runLua(t, `assert(not pcall(require, 'm'))`)
}
