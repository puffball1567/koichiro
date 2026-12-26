package flow

import (
	"sort"

	"github.com/puffball1567/koichiro/internal/asm"
)

// block is instructions that are always run together.
type block struct {
	from, to int
	succ     []int
	out      bool // a way through the text ends here
	ends     bool // by running past the last instruction
	reached  bool
	loop     bool // may run more than once
	always   bool // is on every way that ends
	dirty    bool
}

type graph struct {
	blocks []*block
	order  []int // the blocks that are reached, in the order of events
}

// target is the instruction that a jump inside the text goes to.
func target(p *asm.Program, d *asm.Dest) (int, bool) {
	if d.Symbol == "" || d.Bound != 0 || d.Reg != asm.NoReg || d.Mem != nil {
		return 0, false
	}
	n, ok := p.Labels[d.Symbol]
	return n, ok && n >= 0 && n <= len(p.Insts)
}

func newGraph(p *asm.Program) *graph {
	n := len(p.Insts)
	head := make([]bool, n+1)
	head[0] = true
	for i := range p.Insts {
		e := &p.Insts[i].Effects
		switch e.Flow {
		case asm.Next, asm.Call, asm.Syscall:
			continue
		case asm.Jump, asm.Branch:
			if t, ok := target(p, &e.Dest); ok {
				head[t] = true
			}
		}
		head[i+1] = true
	}
	g := &graph{}
	at := make([]int, n+1)
	for i := 0; i < n; i++ {
		if head[i] {
			g.blocks = append(g.blocks, &block{from: i, dirty: true})
		}
		at[i] = len(g.blocks) - 1
		g.blocks[at[i]].to = i + 1
	}
	for _, b := range g.blocks {
		goTo := func(t int) {
			if t == n {
				b.out, b.ends = true, true
			} else if len(b.succ) == 0 || b.succ[0] != at[t] {
				b.succ = append(b.succ, at[t])
			}
		}
		e := &p.Insts[b.to-1].Effects
		switch e.Flow {
		case asm.Next, asm.Call, asm.Syscall:
			goTo(b.to)
		case asm.Jump, asm.Branch:
			if t, ok := target(p, &e.Dest); ok {
				goTo(t)
			} else {
				b.out = true
			}
			if e.Flow == asm.Branch {
				goTo(b.to)
			}
		default:
			b.out = true
		}
	}
	if n > 0 {
		g.sort()
		g.findAlways()
	}
	return g
}

// sort puts a block before those that it leads to, and the blocks of a loop next to each other, those
// first that all ways to the others pass.
func (g *graph) sort() {
	n := len(g.blocks)
	pre := make([][]int, n)
	for i, b := range g.blocks {
		for _, t := range b.succ {
			pre[t] = append(pre[t], i)
		}
	}
	// Reverse postorder, without recursion: a text can be long.
	var post []int
	type visit struct{ b, next int }
	stack := []visit{{0, 0}}
	g.blocks[0].reached = true
	for len(stack) > 0 {
		v := &stack[len(stack)-1]
		if b := g.blocks[v.b]; v.next < len(b.succ) {
			t := b.succ[v.next]
			v.next++
			if !g.blocks[t].reached {
				g.blocks[t].reached = true
				stack = append(stack, visit{t, 0})
			}
			continue
		}
		post = append(post, v.b)
		stack = stack[:len(stack)-1]
	}
	rank, group := make([]int, n), make([]int, n)
	for i, b := range post {
		rank[b] = len(post) - i
	}
	// The strongly connected components, in topological order.
	groups := 0
	for i := len(post) - 1; i >= 0; i-- {
		if group[post[i]] != 0 {
			continue
		}
		groups++
		group[post[i]] = groups
		members := []int{post[i]}
		for k := 0; k < len(members); k++ {
			for _, t := range pre[members[k]] {
				if g.blocks[t].reached && group[t] == 0 {
					group[t] = groups
					members = append(members, t)
				}
			}
		}
		for _, b := range members {
			g.blocks[b].loop = len(members) > 1
			for _, t := range g.blocks[b].succ {
				g.blocks[b].loop = g.blocks[b].loop || t == b
			}
		}
	}
	g.order = append(g.order, post...)
	sort.Slice(g.order, func(i, j int) bool {
		x, y := g.order[i], g.order[j]
		if group[x] != group[y] {
			return group[x] < group[y]
		}
		return rank[x] < rank[y]
	})
}

// findAlways marks the blocks that no way from the start to an end avoids. They are all on any one way:
// those that nothing reached from the blocks before them leads past.
func (g *graph) findAlways() {
	n := len(g.blocks)
	from := make([]int, n)
	for i := range from {
		from[i] = -1
	}
	queue := []int{0}
	last := -1
	for k := 0; k < len(queue) && last < 0; k++ {
		b := queue[k]
		if g.blocks[b].out {
			last = b
		}
		for _, t := range g.blocks[b].succ {
			if t != 0 && from[t] < 0 {
				from[t] = b
				queue = append(queue, t)
			}
		}
	}
	if last < 0 { // no way ends: only what comes before the first choice is certain
		for b := 0; !g.blocks[b].always; b = g.blocks[b].succ[0] {
			g.blocks[b].always = true
			if len(g.blocks[b].succ) != 1 {
				break
			}
		}
		return
	}
	var way []int
	for b := last; b >= 0; b = from[b] {
		way = append(way, b)
	}
	place := make([]int, n) // 1 + the place on the way
	for i, b := range way {
		place[b] = len(way) - i
	}
	seen := make([]bool, n)
	far := 1
	for i := 1; i <= len(way); i++ {
		b := way[len(way)-i]
		g.blocks[b].always = far <= i
		stack := []int{b}
		for len(stack) > 0 {
			b := g.blocks[stack[len(stack)-1]]
			stack = stack[:len(stack)-1]
			if b.out {
				far = max(far, len(way)+1)
			}
			for _, t := range b.succ {
				if place[t] > 0 {
					far = max(far, place[t])
				} else if !seen[t] {
					seen[t] = true
					stack = append(stack, t)
				}
			}
		}
	}
}
