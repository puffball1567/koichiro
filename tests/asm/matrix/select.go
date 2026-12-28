package matrix

import "fmt"

// Selection is the cells to run, and what became of those that were asked for.
type Selection struct {
	Cells   []Cell
	Asked   int            // the combinations that were looked at
	Again   int            // those that were there already
	LeftOut map[string]int // those that are not written, by reason
	// Impossible are pairs of values that no cell can have, with a reason.
	Pairs, Impossible int
	Reasons           map[string]int
	index             map[Cell]bool
}

func NewSelection() *Selection {
	return &Selection{LeftOut: map[string]int{}, Reasons: map[string]int{}, index: map[Cell]bool{}}
}

// Add asks for a cell.
func (s *Selection) Add(c Cell) bool {
	s.Asked++
	if reason := c.LeftOut(); reason != "" {
		s.LeftOut[reason]++
		return false
	}
	if s.index[c] {
		s.Again++
		return true
	}
	s.index[c] = true
	s.Cells = append(s.Cells, c)
	return true
}

func (s *Selection) Has(c Cell) bool { return s.index[c] }

// Check fails where a combination is neither run nor left out for a reason.
func (s *Selection) Check() error {
	left := 0
	for reason, n := range s.LeftOut {
		if reason == "" {
			return fmt.Errorf("%d cells are left out without a reason", n)
		}
		left += n
	}
	if s.Asked != len(s.Cells)+s.Again+left {
		return fmt.Errorf("%d cells asked for, but %d run, %d twice and %d left out", s.Asked, len(s.Cells), s.Again, left)
	}
	return nil
}

// Product adds every combination of the values of some dimensions to a cell.
func (s *Selection) Product(base Cell, dims ...int) {
	if len(dims) == 0 {
		s.Add(base)
		return
	}
	for v := range Dimensions[dims[0]].Values {
		c := base
		c.Set(dims[0], v)
		s.Product(c, dims[1:]...)
	}
}

// pair is two values of two dimensions.
type pair struct{ d1, v1, d2, v2 int }

func (p pair) in(c Cell) bool { return c.Get(p.d1) == p.v1 && c.Get(p.d2) == p.v2 }

// AllPairs adds cells until each two values of any two dimensions are together in one of them. A pair
// that no cell can have is counted with the reason of the plainest cell that has it.
func (s *Selection) AllPairs() {
	missing := map[pair]bool{}
	var order []pair
	for d1 := range Dimensions {
		for d2 := d1 + 1; d2 < len(Dimensions); d2++ {
			for v1 := range Dimensions[d1].Values {
				for v2 := range Dimensions[d2].Values {
					p := pair{d1, v1, d2, v2}
					order = append(order, p)
					missing[p] = true
				}
			}
		}
	}
	s.Pairs = len(order)
	cover := func(c Cell) (n int) {
		for d1 := range Dimensions {
			for d2 := d1 + 1; d2 < len(Dimensions); d2++ {
				if missing[pair{d1, c.Get(d1), d2, c.Get(d2)}] {
					n++
				}
			}
		}
		return n
	}
	random := uint64(1)
	next := func(n int) int {
		random = random*6364136223846793005 + 1442695040888963407
		return int(random >> 33 % uint64(n))
	}
	for _, p := range order {
		if !missing[p] {
			continue
		}
		var plainest Cell
		plainest.Set(p.d1, p.v1)
		plainest.Set(p.d2, p.v2)
		plainest.Set(p.d1, p.v1)
		best, found := plainest, p.in(plainest) && plainest.LeftOut() == ""
		covered := 0
		if found {
			covered = cover(best)
		}
		// Change some of the other values at random, and keep the cell that has the most new pairs.
		for try, tries := 0, 0; try < 60 && tries < 20000; tries++ {
			c := plainest
			for range next(len(Dimensions)) + 1 {
				d := next(len(Dimensions))
				if d != p.d1 && d != p.d2 {
					c.Set(d, next(len(Dimensions[d].Values)))
				}
			}
			if !p.in(c) || c.LeftOut() != "" {
				continue
			}
			try++
			if n := cover(c); !found || n > covered {
				best, covered, found = c, n, true
			}
		}
		if !found {
			reason := plainest.LeftOut()
			if reason == "" {
				reason = "the values exclude each other"
			}
			s.Impossible++
			s.Reasons[reason]++
			continue
		}
		s.Add(best)
		for d1 := range Dimensions {
			for d2 := d1 + 1; d2 < len(Dimensions); d2++ {
				delete(missing, pair{d1, best.Get(d1), d2, best.Get(d2)})
			}
		}
	}
}

// Twin is the nearest harmless cell: one that differs in a single dimension.
func Twin(c Cell) (Cell, bool) {
	// the state first, then what is done with it
	for _, d := range []int{1, 13, 8, 6, 3, 7, 0, 5, 2, 4} {
		var best Cell
		found := false
		for v := range Dimensions[d].Values {
			t := c
			t.Set(d, v)
			if t == c || t.LeftOut() != "" || t.differs(c) != 1 {
				continue
			}
			verdict := Judge(t)
			if verdict.Bad() || found && !verdict.MustPass {
				continue
			}
			best, found = t, true
			if verdict.MustPass {
				break
			}
		}
		if found {
			return best, true
		}
	}
	return Cell{}, false
}

func (c Cell) differs(o Cell) (n int) {
	for d := range Dimensions {
		if c.Get(d) != o.Get(d) {
			n++
		}
	}
	return n
}
