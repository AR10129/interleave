package interleave

// clock is a vector clock: clock[g] is how many steps of goroutine g are known
// to have happened before "now". Missing entries are zero.
type clock []uint32

func (c clock) at(g int) uint32 {
	if g < len(c) {
		return c[g]
	}
	return 0
}

func (c clock) clone() clock { return append(clock(nil), c...) }

func (c *clock) tick(g int) uint32 {
	for len(*c) <= g {
		*c = append(*c, 0)
	}
	(*c)[g]++
	return (*c)[g]
}

// join raises c to the elementwise maximum of c and d.
func (c *clock) join(d clock) {
	for len(*c) < len(d) {
		*c = append(*c, 0)
	}
	for i, v := range d {
		if v > (*c)[i] {
			(*c)[i] = v
		}
	}
}
