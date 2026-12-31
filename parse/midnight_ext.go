package parse

import "strings"

// Extensions are the file extensions of Midnight source files. The first is
// canonical; both are recognized everywhere (loading, require, the CLI).
var Extensions = []string{".mn", ".midnight"}

// IsMidnightPath reports whether path has a Midnight extension.
func IsMidnightPath(path string) bool {
	for _, ext := range Extensions {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

// IsDefinitionPath reports whether path is a definition file, ex. `app.d.mn`:
// types for something that isn't written in Midnight. It's never run or compiled.
func IsDefinitionPath(path string) bool {
	return IsMidnightPath(path) && strings.HasSuffix(TrimMidnightExt(path), ".d")
}

// TrimMidnightExt removes a Midnight extension from path, if it has one.
func TrimMidnightExt(path string) string {
	for _, ext := range Extensions {
		if strings.HasSuffix(path, ext) {
			return strings.TrimSuffix(path, ext)
		}
	}
	return path
}
