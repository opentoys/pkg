// Package ac implements byte-oriented Aho-Corasick matching.
package structx

import (
	"errors"
	"io"
	"sort"
	"strings"
)

// Match uses byte offsets: Start inclusive, End exclusive.
type AcMatch[V any] struct {
	Start, End int
	Pattern    string
	Value      V
}
type acedge struct {
	b    byte
	next int
}
type acnode struct {
	small                  []acedge
	large                  map[byte]int
	fail, output, terminal int
}

func (n *acnode) get(b byte) int {
	if n.large != nil {
		return n.large[b]
	}
	for _, e := range n.small {
		if e.b == b {
			return e.next
		}
	}
	return 0
}
func (n *acnode) put(b byte, next int) {
	if n.large != nil {
		n.large[b] = next
		return
	}
	if len(n.small) < 8 {
		n.small = append(n.small, acedge{b, next})
		return
	}
	n.large = make(map[byte]int, len(n.small)+1)
	for _, e := range n.small {
		n.large[e.b] = e.next
	}
	n.large[b] = next
	n.small = nil
}
func (n *acnode) each(fn func(byte, int)) {
	if n.large != nil {
		for b, i := range n.large {
			fn(b, i)
		}
		return
	}
	for _, e := range n.small {
		fn(e.b, e.next)
	}
}

type acpattern[V any] struct {
	text  string
	value V
}

// Automaton must not be copied after first use. Add and Build must not run
// concurrently with any operation. After Build, queries may run concurrently.
// The zero value is usable. Values are stored by assignment, not deep copied.
type Automaton[V any] struct {
	nodes    []acnode
	patterns []acpattern[V]
	built    bool
}

func NewAC[V any]() *Automaton[V] { return &Automaton[V]{} }

// Add inserts a pattern or updates its value. Empty patterns and additions
// after Build panic. It returns true for a newly inserted pattern.
func (a *Automaton[V]) Add(s string, v V) bool {
	if a.built {
		panic("ac: Add after Build")
	}
	if s == "" {
		panic("ac: empty pattern")
	}
	if len(a.nodes) == 0 {
		a.nodes = append(a.nodes, acnode{})
	}
	state := 0
	for i := 0; i < len(s); i++ {
		next := a.nodes[state].get(s[i])
		if next == 0 {
			next = len(a.nodes)
			a.nodes = append(a.nodes, acnode{})
			a.nodes[state].put(s[i], next)
		}
		state = next
	}
	if id := a.nodes[state].terminal; id != 0 {
		a.patterns[id-1].value = v
		return false
	}
	a.patterns = append(a.patterns, acpattern[V]{strings.Clone(s), v})
	a.nodes[state].terminal = len(a.patterns)
	return true
}

// Len returns the number of distinct patterns.
func (a *Automaton[V]) Len() int { return len(a.patterns) }

// Build finalizes the automaton. It is idempotent.
func (a *Automaton[V]) Build() {
	if a.built {
		return
	}
	if len(a.nodes) == 0 {
		a.nodes = append(a.nodes, acnode{})
	}
	q := make([]int, 0, len(a.nodes)-1)
	a.nodes[0].each(func(_ byte, i int) { q = append(q, i) })
	for head := 0; head < len(q); head++ {
		p := q[head]
		a.nodes[p].each(func(b byte, c int) {
			f := a.nodes[p].fail
			for f != 0 && a.nodes[f].get(b) == 0 {
				f = a.nodes[f].fail
			}
			f = a.nodes[f].get(b)
			a.nodes[c].fail = f
			if a.nodes[f].terminal != 0 {
				a.nodes[c].output = f
			} else {
				a.nodes[c].output = a.nodes[f].output
			}
			q = append(q, c)
		})
	}
	a.built = true
}
func (a *Automaton[V]) ready() {
	if !a.built {
		panic("ac: Build required before matching")
	}
}
func (a *Automaton[V]) advance(state int, b byte) int {
	for {
		if next := a.nodes[state].get(b); next != 0 {
			return next
		}
		if state == 0 {
			return 0
		}
		state = a.nodes[state].fail
	}
}

// Walk reports matches by increasing end offset, longest first at equal end.
// Returning false stops immediately. The callback must not mutate the automaton.
func (a *Automaton[V]) Walk(text string, fn func(AcMatch[V]) bool) {
	a.ready()
	state := 0
	for i := 0; i < len(text); i++ {
		state = a.advance(state, text[i])
		for n := state; n != 0; n = a.nodes[n].output {
			if id := a.nodes[n].terminal; id != 0 {
				p := a.patterns[id-1]
				if !fn(AcMatch[V]{i + 1 - len(p.text), i + 1, p.text, p.value}) {
					return
				}
			}
		}
	}
}

// Contains reports whether any pattern occurs.
func (a *Automaton[V]) Contains(text string) bool {
	a.ready()
	state := 0
	for i := 0; i < len(text); i++ {
		state = a.advance(state, text[i])
		if a.nodes[state].terminal != 0 || a.nodes[state].output != 0 {
			return true
		}
	}
	return false
}

// FindFirst returns the earliest ending match, longest on ties.
func (a *Automaton[V]) FindFirst(text string) (m AcMatch[V], ok bool) {
	a.Walk(text, func(x AcMatch[V]) bool { m = x; ok = true; return false })
	return
}

// FindAll returns all matches, including overlapping matches.
func (a *Automaton[V]) FindAll(text string) []AcMatch[V] {
	var out []AcMatch[V]
	a.Walk(text, func(m AcMatch[V]) bool { out = append(out, m); return true })
	return out
}

// Replace replaces the union of overlapping match ranges. Adjacent ranges
// are replaced separately. Each range is replaced once, not once per pattern.
// Uses O(len(text)) auxiliary memory when matches exist.
func (a *Automaton[V]) Replace(text, replacement string) string {
	a.ready()
	var ends []int
	state := 0
	for i := 0; i < len(text); i++ {
		state = a.advance(state, text[i])
		n := state
		if a.nodes[n].terminal == 0 {
			n = a.nodes[n].output
		}
		if n == 0 {
			continue
		}
		p := a.patterns[a.nodes[n].terminal-1]
		if ends == nil {
			ends = make([]int, len(text))
		}
		start := i + 1 - len(p.text)
		ends[start] = i + 1
	}
	if ends == nil {
		return text
	}
	var b strings.Builder
	pos := 0
	for i := 0; i < len(ends); {
		if ends[i] == 0 {
			i++
			continue
		}
		end := ends[i]
		for j := i + 1; j < end; j++ {
			if ends[j] > end {
				end = ends[j]
			}
		}
		b.WriteString(text[pos:i])
		b.WriteString(replacement)
		pos = end
		i = end
	}
	b.WriteString(text[pos:])
	return b.String()
}

// ReplaceFunc replaces matches using fn. Matches are selected leftmost-first;
// when multiple patterns start at the same byte, the longest one wins. Selected
// matches never overlap, and fn is called once per selected match in text order.
// If no match is found, text is returned unchanged. A nil callback panics.
// The callback must not mutate the automaton.
func (a *Automaton[V]) ReplaceFunc(text string, fn func(AcMatch[V]) string) string {
	a.ready()
	if fn == nil {
		panic("ac: nil ReplaceFunc callback")
	}

	matches := a.FindAll(text)
	if len(matches) == 0 {
		return text
	}

	// Walk emits by end offset, not start offset. Sort to apply the documented
	// leftmost-longest policy deterministically.
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Start != matches[j].Start {
			return matches[i].Start < matches[j].Start
		}
		if matches[i].End != matches[j].End {
			return matches[i].End > matches[j].End
		}
		return matches[i].Pattern < matches[j].Pattern
	})

	var b strings.Builder
	last := 0
	for _, m := range matches {
		if m.Start < last {
			continue // Overlaps an already selected (earlier/longer) match.
		}
		b.WriteString(text[last:m.Start])
		b.WriteString(fn(m))
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String()
}

// Scanner keeps matching state across chunks. Each scanner belongs to one
// goroutine. Offsets are relative to the start of the stream.
type Scanner[V any] struct {
	a             *Automaton[V]
	state, offset int
}

func (a *Automaton[V]) NewScanner() *Scanner[V] { a.ready(); return &Scanner[V]{a: a} }

// Reset discards stream state.
func (s *Scanner[V]) Reset() { s.state = 0; s.offset = 0 }

// feedByte consumes one byte and reports matches ending at this byte.
func (s *Scanner[V]) feedByte(b byte, fn func(AcMatch[V])) {
	s.state = s.a.advance(s.state, b)
	s.offset++
	for n := s.state; n != 0; n = s.a.nodes[n].output {
		if id := s.a.nodes[n].terminal; id != 0 {
			p := s.a.patterns[id-1]
			fn(AcMatch[V]{s.offset - len(p.text), s.offset, p.text, p.value})
		}
	}
}

// Feed consumes a string chunk and reports every match, including matches
// spanning multiple calls. The callback must not call Feed, Scan, or Reset
// on this scanner.
func (s *Scanner[V]) Feed(chunk string, fn func(AcMatch[V])) {
	if len(chunk) > int(^uint(0)>>1)-s.offset {
		panic("ac: stream offset overflow")
	}
	for i := 0; i < len(chunk); i++ {
		s.feedByte(chunk[i], fn)
	}
}

// Scan reads r incrementally and reports every match. It preserves matching
// state across read boundaries, so patterns may span multiple reads. Match
// offsets are global byte offsets from the beginning of this scanner's stream.
// Scan does not close r. EOF is treated as successful completion; other read
// errors are returned after any bytes delivered alongside the error are fed.
// The callback must not call Feed, Scan, or Reset on this scanner.
func (s *Scanner[V]) Scan(r io.Reader, fn func(AcMatch[V])) error {
	const bufferSize = 32 * 1024
	const maxConsecutiveEmptyReads = 100

	buf := make([]byte, bufferSize)
	emptyReads := 0
	maxInt := int(^uint(0) >> 1)

	for {
		n, err := r.Read(buf)
		if n < 0 || n > len(buf) {
			return errors.New("ac: invalid Read count")
		}

		if n > 0 {
			if n > maxInt-s.offset {
				return errors.New("ac: stream offset overflow")
			}
			for i := 0; i < n; i++ {
				s.feedByte(buf[i], fn)
			}
			emptyReads = 0
		} else if err == nil {
			emptyReads++
			if emptyReads >= maxConsecutiveEmptyReads {
				return io.ErrNoProgress
			}
		}

		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
