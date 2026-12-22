package pm

import (
	"strings"
	"testing"
	"time"
)

// Patterns that take a backtracking matcher very long run out of its budget,
// and take the regexp instead.
func TestDirectBudget(t *testing.T) {
	src := []byte(strings.Repeat("a", 20000))
	for _, p := range []string{".-a.-a.-a.-b", "a*a*a*a*b", "(.*)(.*)(.*)(.*)b", "a+$b", "^(.-)a(.-)a(.-)x$"} {
		prog := getProgram(p)
		if prog.items == nil {
			t.Fatalf("%q isn't direct", p)
		}
		start := time.Now()
		matches, err := Find(p, src, 0, -1)
		if err != nil || len(matches) != 0 {
			t.Errorf("%q: got %d matches, %v", p, len(matches), err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%q took %s", p, took)
		}
	}
	if _, ok := getProgram(".-a.-a.-a.-b").findDirect(src, 0, 1); ok {
		t.Error("should run out of budget")
	}
	if _, ok := getProgram("^(a*)$").findDirect(src, 0, 1); !ok {
		t.Error("shouldn't run out of budget")
	}
}

func BenchmarkBlankLine(b *testing.B) { benchLine(b, "^%s*$") }
func BenchmarkHeading(b *testing.B)   { benchLine(b, "^%s*(#+)%s+(.-)%s*$") }
func BenchmarkTrimEnd(b *testing.B)   { benchLine(b, "%s+$") }
func BenchmarkLink(b *testing.B)      { benchLine(b, "%[([^%]]*)%]%(([^)]*)%)") }

func benchLine(b *testing.B, p string) {
	src := []byte("## The markup runtime, see [the docs](https://example.com/docs) for more  ")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Find(p, src, 0, 1); err != nil {
			b.Fatal(err)
		}
	}
}
