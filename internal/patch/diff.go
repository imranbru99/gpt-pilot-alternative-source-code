// Package patch compares texts, reads and writes unified patches, and puts single hunks into a file that may have
// changed in the meantime. Lines keep their endings, so a file comes out exactly as it should, byte by byte.
package patch

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Line is one line of a hunk. Op is " ", "-" or "+". Text keeps its line ending.
type Line struct {
	Op   string `json:"o"`
	Text string `json:"t"`
}

// Hunk is a group of neighbouring changes. Starts count from 1, as in a unified patch.
type Hunk struct {
	OldStart int    `json:"a"`
	NewStart int    `json:"b"`
	Lines    []Line `json:"l"`
}

const context = 3

// IsText reports whether a file can be shown and changed line by line.
func IsText(s string) bool { return utf8.ValidString(s) && !strings.Contains(s, "\x00") }

// Split cuts a text into lines that keep their endings.
func Split(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func (h Hunk) side(skip string) []string {
	out := []string{}
	for _, l := range h.Lines {
		if l.Op != skip {
			out = append(out, l.Text)
		}
	}
	return out
}

// Old returns the lines the hunk expects, New the lines it leaves.
func (h Hunk) Old() []string { return h.side("+") }
func (h Hunk) New() []string { return h.side("-") }

// Count returns the number of added and removed lines.
func (h Hunk) Count() (add, del int) {
	for _, l := range h.Lines {
		switch l.Op {
		case "+":
			add++
		case "-":
			del++
		}
	}
	return
}

// Diff returns the hunks that turn a into b.
func Diff(a, b string) []Hunk {
	if a == b {
		return nil
	}
	x, y := Split(a), Split(b)
	gone, came := compare(x, y)
	out, i, j := []Hunk{}, 0, 0
	var cur *Hunk
	quiet := 0 // unchanged lines at the end of the current hunk
	shut := func() {
		if cur != nil {
			if quiet > context {
				cur.Lines = cur.Lines[:len(cur.Lines)-(quiet-context)]
			}
			out = append(out, *cur)
			cur = nil
		}
	}
	for i < len(x) || j < len(y) {
		if (i < len(x) && gone[i]) || (j < len(y) && came[j]) {
			if cur == nil {
				n := min(context, i)
				cur = &Hunk{OldStart: i - n + 1, NewStart: j - n + 1}
				for _, l := range x[i-n : i] {
					cur.Lines = append(cur.Lines, Line{" ", l})
				}
			}
			for ; i < len(x) && gone[i]; i++ {
				cur.Lines = append(cur.Lines, Line{"-", x[i]})
			}
			for ; j < len(y) && came[j]; j++ {
				cur.Lines = append(cur.Lines, Line{"+", y[j]})
			}
			quiet = 0
			continue
		}
		if cur != nil {
			cur.Lines = append(cur.Lines, Line{" ", x[i]})
			if quiet++; quiet > 2*context {
				shut()
			}
		}
		i++
		j++
	}
	shut()
	for k := range out { // a side without lines is counted from the line before it
		if len(out[k].Old()) == 0 {
			out[k].OldStart--
		}
		if len(out[k].New()) == 0 {
			out[k].NewStart--
		}
	}
	return out
}

// Likeness is the share of lines two texts have in common, from 0 to 1.
func Likeness(a, b string) float64 {
	x, y := Split(a), Split(b)
	if len(x)+len(y) == 0 {
		return 1
	}
	have := map[string]int{}
	for _, l := range x {
		have[l]++
	}
	same := 0
	for _, l := range y {
		if have[l] > 0 {
			have[l]--
			same++
		}
	}
	return float64(2*same) / float64(len(x)+len(y))
}

type comparer struct {
	a, b       []int
	gone, came []bool
}

func compare(x, y []string) (gone, came []bool) {
	ids := map[string]int{}
	num := func(ls []string) []int {
		out := make([]int, len(ls))
		for i, l := range ls {
			n, ok := ids[l]
			if !ok {
				n = len(ids)
				ids[l] = n
			}
			out[i] = n
		}
		return out
	}
	c := &comparer{a: num(x), b: num(y), gone: make([]bool, len(x)), came: make([]bool, len(y))}
	c.walk(0, len(x), 0, len(y))
	return c.gone, c.came
}

// mostEdits bounds the exact search. Texts that differ more are first cut at lines that occur once in both.
const mostEdits = 900

func (c *comparer) walk(a0, a1, b0, b1 int) {
	for a0 < a1 && b0 < b1 && c.a[a0] == c.b[b0] {
		a0++
		b0++
	}
	for a0 < a1 && b0 < b1 && c.a[a1-1] == c.b[b1-1] {
		a1--
		b1--
	}
	if a0 == a1 || b0 == b1 || !c.exact(a0, a1, b0, b1) && !c.anchors(a0, a1, b0, b1) {
		for i := a0; i < a1; i++ {
			c.gone[i] = true
		}
		for j := b0; j < b1; j++ {
			c.came[j] = true
		}
	}
}

// exact is the greedy search for the shortest edit script by Eugene W. Myers.
func (c *comparer) exact(a0, a1, b0, b1 int) bool {
	a, b := c.a[a0:a1], c.b[b0:b1]
	n, m := len(a), len(b)
	most := min(n+m, mostEdits)
	v := make([]int, 2*most+3)
	at := func(k int) int { return k + most + 1 }
	trail := [][]int{}
	for d := 0; d <= most; d++ {
		trail = append(trail, slices.Clone(v[at(-d)-1:at(d)+2]))
		for k := -d; k <= d; k += 2 {
			x := 0
			if k == -d || k != d && v[at(k-1)] < v[at(k+1)] {
				x = v[at(k+1)]
			} else {
				x = v[at(k-1)] + 1
			}
			for x < n && x-k < m && x-k >= 0 && a[x] == b[x-k] {
				x++
			}
			v[at(k)] = x
			if x < n || x-k < m {
				continue
			}
			y := x - k
			for ; d > 0; d-- { // walk back along the trail
				was, k := trail[d], x-y
				get := func(q int) int { return was[q+d+1] }
				down := k == -d || k != d && get(k-1) < get(k+1)
				pk := k - 1
				if down {
					pk = k + 1
				}
				px := get(pk)
				py := px - pk
				for x > px && y > py && x > 0 && y > 0 && !(down && x == px) && !(!down && x == px+1 && y == py) {
					x--
					y--
				}
				if down {
					c.came[b0+py] = true
				} else {
					c.gone[a0+px] = true
				}
				x, y = px, py
			}
			return true
		}
	}
	return false
}

// anchors cuts both texts at lines that occur exactly once in each and stand in the same order.
func (c *comparer) anchors(a0, a1, b0, b1 int) bool {
	type spot struct{ na, nb, i, j int }
	seen := map[int]*spot{}
	for i := a0; i < a1; i++ {
		s := seen[c.a[i]]
		if s == nil {
			s = &spot{}
			seen[c.a[i]] = s
		}
		s.na, s.i = s.na+1, i
	}
	for j := b0; j < b1; j++ {
		if s := seen[c.b[j]]; s != nil {
			s.nb, s.j = s.nb+1, j
		}
	}
	ps := []*spot{}
	for i := a0; i < a1; i++ {
		if s := seen[c.a[i]]; s.na == 1 && s.nb == 1 {
			ps = append(ps, s)
		}
	}
	// the longest run in which the places in b rise as well
	ends, prev := []int{}, make([]int, len(ps))
	for p := range ps {
		k, _ := slices.BinarySearchFunc(ends, ps[p].j, func(e, j int) int { return ps[e].j - j })
		prev[p] = -1
		if k > 0 {
			prev[p] = ends[k-1]
		}
		if k == len(ends) {
			ends = append(ends, p)
		} else {
			ends[k] = p
		}
	}
	if len(ends) == 0 {
		return false
	}
	run := []*spot{}
	for p := ends[len(ends)-1]; p >= 0; p = prev[p] {
		run = append(run, ps[p])
	}
	slices.Reverse(run)
	for _, s := range run {
		c.walk(a0, s.i, b0, s.j)
		a0, b0 = s.i+1, s.j+1
	}
	c.walk(a0, a1, b0, b1)
	return true
}
