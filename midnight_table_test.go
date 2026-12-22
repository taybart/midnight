package lua

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// order lists a table's entries in Next's order
func order(tb *LTable) string {
	var out []string
	for k, v := tb.Next(LNil); k != LNil; k, v = tb.Next(k) {
		out = append(out, k.String()+"="+v.String())
	}
	return strings.Join(out, " ")
}

// String keys behave the same in fields as in strdict, and when moving from
// one to the other: insertion order, and deleted keys keeping their place.
func TestTableSmallKeys(t *testing.T) {
	for _, n := range []int{1, smallKeys - 1, smallKeys, smallKeys + 1, 3 * smallKeys} {
		for _, hcap := range []int{0, n} {
			tb := newLTable(0, hcap)
			want := []string{}
			for i := 0; i < n; i++ {
				tb.RawSetString(fmt.Sprintf("k%d", i), LNumber(i))
				want = append(want, fmt.Sprintf("k%d=%d", i, i))
			}
			if got := order(tb); got != strings.Join(want, " ") {
				t.Fatalf("n=%d: got %s", n, got)
			}
			// delete, grow past smallKeys, then put it back
			tb.RawSetString("k0", LNil)
			if v := tb.RawGetString("k0"); v != LNil {
				t.Fatalf("n=%d: deleted key is %v", n, v)
			}
			if got := order(tb); got != strings.Join(want[1:], " ") {
				t.Fatalf("n=%d: after delete got %s", n, got)
			}
			for i := n; i < n+smallKeys; i++ {
				tb.RawSetString(fmt.Sprintf("k%d", i), LNumber(i))
				want = append(want, fmt.Sprintf("k%d=%d", i, i))
			}
			tb.RawSetString("k0", LNumber(0))
			if got := order(tb); got != strings.Join(want, " ") {
				t.Fatalf("n=%d: after growing got %s", n, got)
			}
			seen := 0
			tb.ForEach(func(k, v LValue) {
				if tb.RawGet(k) != v || tb.RawGetH(k) != v {
					t.Errorf("n=%d: %v doesn't match", n, k)
				}
				seen++
			})
			if seen != len(want) {
				t.Errorf("n=%d: ForEach saw %d of %d", n, seen, len(want))
			}
		}
	}
}

// Clearing a table while iterating it is allowed in lua.
func TestTableClearWhileIterating(t *testing.T) {
	for _, n := range []int{3, smallKeys, 20} {
		tb := newLTable(0, 0)
		for i := 0; i < n; i++ {
			tb.RawSetString(fmt.Sprintf("k%d", i), LTrue)
		}
		seen := 0
		for k, _ := tb.Next(LNil); k != LNil; k, _ = tb.Next(k) {
			tb.RawSet(k, LNil)
			seen++
		}
		if k, _ := tb.Next(LNil); seen != n || k != LNil {
			t.Errorf("n=%d: saw %d, left %v", n, seen, k)
		}
	}
}

// Frozen tables are shared between goroutines, so iterating one can't write to
// it (Next used to index the keys the first time, a fatal concurrent map write).
func TestFrozenTableConcurrentNext(t *testing.T) {
	for r := 0; r < 20; r++ {
		tb := newLTable(0, 0)
		for i := 0; i < 200; i++ {
			tb.RawSetString(fmt.Sprintf("k%d", i), LNumber(i))
		}
		tb.FreezeAll()
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				n := 0
				for k, _ := tb.Next(LNil); k != LNil; k, _ = tb.Next(k) {
					n++
				}
				if n != 200 {
					t.Errorf("saw %d keys", n)
				}
			}()
		}
		wg.Wait()
	}
}
