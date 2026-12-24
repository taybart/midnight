package lua

// midnight: files can come from an fs.FS (ex. an app packed into one file)
// instead of the disk. Reads (require, dofile, loadfile, io.open for reading,
// io.lines, io.input) look in it first, then on disk. Writes always go to
// disk, except to a path the fs has: later reads would get the fs's copy, so
// the write would look lost, and it's an error instead.
//
// Its paths are relative to its root, as if that was the working directory
// ("./pages/home.mn" and "pages/home.mn" are the same file). Absolute paths,
// and ones that start with "..", are only looked for on disk. Processes
// (io.popen, os.execute) only see the disk.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

var errPackedFile = errors.New("file is packed, it can't be changed")

var packedFS atomic.Pointer[fs.FS]

// SetFS sets the fs that files are read from before the disk, for every state
// (nil, the default, only uses the disk). Set it before running any code.
func SetFS(fsys fs.FS) {
	if fsys == nil {
		packedFS.Store(nil)
	} else {
		packedFS.Store(&fsys)
	}
	// (a path can be another file now)
	compiledFiles.Lock()
	defer compiledFiles.Unlock()
	compiledFiles.protos = nil
}

// statPacked finds path in the fs. ok is false if there's no fs, or path isn't
// a file in it (dirs aren't files).
func statPacked(path string) (fsys fs.FS, name string, info fs.FileInfo, ok bool) {
	p := packedFS.Load()
	if p == nil || path == "" {
		return nil, "", nil, false
	}
	name = filepath.ToSlash(filepath.Clean(path))
	if !fs.ValidPath(name) {
		return nil, "", nil, false
	}
	info, err := fs.Stat(*p, name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, "", nil, false
	}
	return *p, name, info, true
}

// checkNotPacked errors for a path the fs has, before op changes it on disk
func checkNotPacked(op, path string) error {
	if _, _, _, ok := statPacked(path); ok {
		return &fs.PathError{Op: op, Path: path, Err: errPackedFile}
	}
	return nil
}

// ioFile is what the io library needs from a file: an *os.File, or a
// packedFile
type ioFile interface {
	io.ReadWriteSeeker
	io.Closer
	Name() string
}

// packedFile is an open file of the fs, read only
type packedFile struct {
	*bytes.Reader
	path string
}

func (f *packedFile) Name() string { return f.path }
func (f *packedFile) Close() error { return nil }
func (f *packedFile) Write([]byte) (int, error) {
	return 0, &fs.PathError{Op: "write", Path: f.path, Err: errPackedFile}
}

// openFile is os.OpenFile, w/ the fs's files
func openFile(path string, flag int, perm os.FileMode) (ioFile, error) {
	if flag != os.O_RDONLY {
		if err := checkNotPacked("open", path); err != nil {
			return nil, err
		}
	} else if fsys, name, _, ok := statPacked(path); ok {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		return &packedFile{Reader: bytes.NewReader(data), path: path}, nil
	}
	f, err := os.OpenFile(path, flag, perm)
	if err != nil {
		return nil, err // (not f, a nil *os.File isn't a nil ioFile)
	}
	return f, nil
}
