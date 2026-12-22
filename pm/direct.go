package pm

// A direct matcher for patterns made of classes, repeats, and captures (so not
// %b, %f, or back references): it backtracks like Lua's own, w/ a table of the
// bytes each class matches. There's almost nothing to set up, so it's a lot
// faster than a regexp on short strings, which most are.
//
// Backtracking can take very long on some patterns (ex. `.-a.-b.-c` w/o a
// match in a long string). So it has a budget of steps, in proportion to the
// string: when that runs out, Find starts over w/ the regexp, which takes linear
// time.

type itemKind uint8

const (
	itemOne   itemKind = iota // x
	itemOpt                   // x?
	itemStar                  // x*
	itemPlus                  // x+
	itemLazy                  // x-
	itemOpen                  // ( of capture n
	itemClose                 // ) of capture n
	itemPos                   // () (capture n)
)

type item struct {
	kind itemKind
	// for x* and x+: nothing shorter than the longest run can match (what's next
	// can't start w/ an x), so there's no need to backtrack
	possessive bool
	n          int
	set        *[256]bool
}

const (
	maxDirectCaptures = 8
	directBudgetBase  = 512
	directBudgetByte  = 8
)

// directItems returns the pattern as items, and how many captures it has.
func directItems(pat *seqPattern) ([]item, int, bool) {
	items, n, ok := appendItems(nil, pat, 0)
	if !ok || n > maxDirectCaptures {
		return nil, 0, false
	}
	for i := range items {
		if it := &items[i]; it.kind == itemStar || it.kind == itemPlus {
			it.possessive = possessive(it.set, items[i+1:])
		}
	}
	return items, n, true
}

func appendItems(items []item, pat *seqPattern, n int) ([]item, int, bool) {
	for _, p := range pat.Patterns {
		switch p := p.(type) {
		case *singlePattern:
			items = append(items, item{kind: itemOne, set: classSet(p.Class)})
		case *repeatPattern:
			kind, ok := map[int]itemKind{'*': itemStar, '+': itemPlus, '-': itemLazy, '?': itemOpt}[int(p.Type)]
			if !ok {
				return nil, 0, false
			}
			items = append(items, item{kind: kind, set: classSet(p.Class)})
		case *posCapPattern:
			items = append(items, item{kind: itemPos, n: n})
			n++
		case *capPattern:
			inner, ok := p.Pattern.(*seqPattern)
			if !ok {
				return nil, 0, false
			}
			id := n
			items = append(items, item{kind: itemOpen, n: id})
			if items, n, ok = appendItems(items, inner, n+1); !ok {
				return nil, 0, false
			}
			items = append(items, item{kind: itemClose, n: id})
		default:
			return nil, 0, false
		}
	}
	return items, n, true
}

func classSet(c class) *[256]bool {
	set := &[256]bool{}
	for b := range set {
		set[b] = c.Matches(b)
	}
	return set
}

func possessive(set *[256]bool, rest []item) bool {
	for _, it := range rest {
		switch it.kind {
		case itemOpen, itemClose, itemPos:
			continue
		}
		for b := range set {
			if set[b] && it.set[b] {
				return false
			}
		}
		if it.kind == itemOne || it.kind == itemPlus {
			return true
		}
	}
	// the end of the pattern: the longest run is what matches, or w/ a `$`,
	// the only one that can
	return true
}

// directMatch is the state of one Find.
type directMatch struct {
	src    []byte
	tail   bool // the pattern ends w/ $
	budget int  // steps left, it's out of them below 0
	caps   [2 * maxDirectCaptures]uint32
}

// match returns where a match of items at sp ends, or -1.
func (m *directMatch) match(items []item, sp int) int {
	src := m.src
	for i := range items {
		it := &items[i]
		m.budget--
		switch it.kind {
		case itemOne:
			if sp >= len(src) || !it.set[src[sp]] {
				return -1
			}
			sp++
		case itemOpen:
			m.caps[2*it.n] = uint32(sp) << 1
		case itemClose:
			m.caps[2*it.n+1] = uint32(sp) << 1
		case itemPos:
			m.caps[2*it.n] = uint32(sp+1)<<1 | 1
			m.caps[2*it.n+1] = uint32(sp+1)<<1 | 1
		case itemOpt:
			if sp < len(src) && it.set[src[sp]] {
				if end := m.match(items[i+1:], sp+1); end >= 0 || m.budget < 0 {
					return end
				}
			}
		case itemStar, itemPlus:
			end := sp
			for end < len(src) && it.set[src[end]] {
				end++
			}
			m.budget -= end - sp
			least := sp
			if it.kind == itemPlus {
				least++
			}
			if end < least {
				return -1
			}
			if it.possessive {
				sp = end
				continue
			}
			for ; end >= least; end-- {
				if e := m.match(items[i+1:], end); e >= 0 || m.budget < 0 {
					return e
				}
			}
			return -1
		case itemLazy:
			for {
				if e := m.match(items[i+1:], sp); e >= 0 || m.budget < 0 {
					return e
				}
				if sp >= len(src) || !it.set[src[sp]] {
					return -1
				}
				sp++
			}
		}
	}
	if m.tail && sp != len(src) {
		return -1
	}
	return sp
}

// oneMatch is a MatchData, its captures, and the list w/ it, in one allocation:
// most calls (string.find and match) only want one.
type oneMatch struct {
	md   MatchData
	list [1]*MatchData
	caps [6]uint32
}

// findDirect is findVM w/ the direct matcher, or returns false if it ran out of
// budget.
func (prog *program) findDirect(src []byte, offset, limit int) ([]*MatchData, bool) {
	if offset > len(src) {
		return []*MatchData{}, true
	}
	items := prog.items
	m := directMatch{src: src, tail: prog.pat.MustTail}
	m.budget = directBudgetBase + directBudgetByte*(len(src)-offset)
	// a match can only start w/ one of these bytes
	var first *[256]bool
	if len(items) > 0 && (items[0].kind == itemOne || items[0].kind == itemPlus) {
		first = items[0].set
	}

	var matches []*MatchData
	for sp := offset; sp <= len(src); {
		start, end := sp, -1
		for {
			if first != nil && !prog.pat.MustHead {
				for start < len(src) && !first[src[start]] {
					start++
				}
			}
			end = m.match(items, start)
			if m.budget < 0 {
				return nil, false
			}
			if end >= 0 || prog.pat.MustHead || start >= len(src) {
				break
			}
			start++
		}
		if end < 0 || !limitAt(&limit, sp, start) {
			break
		}

		n := 2 + 2*prog.ncaps
		var md *MatchData
		if matches == nil && n <= len(oneMatch{}.caps) {
			one := &oneMatch{}
			md = &one.md
			md.captures = one.caps[:n:n]
			matches = one.list[:0]
		} else {
			md = &MatchData{make([]uint32, n)}
		}
		md.captures[0], md.captures[1] = uint32(start)<<1, uint32(end)<<1
		copy(md.captures[2:], m.caps[:])
		matches = append(matches, md)

		sp = max(start+1, end)
		if len(matches) == limit || prog.pat.MustHead {
			break
		}
	}
	if matches == nil {
		matches = []*MatchData{}
	}
	return matches, true
}
