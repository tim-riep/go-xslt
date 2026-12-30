package xsd

import "fmt"

// maxModelSize bounds the particles a content model has when its named groups are
// written out: 30 groups that each refer to the next one twice have 2^30.
const maxModelSize = 1 << 21

// checkModelSizes reports the first content model that is larger.
func (c *compiler) checkModelSizes() error {
	size := map[*modelGroup]int{}
	var of func(p *particle) int
	of = func(p *particle) int {
		if p == nil {
			return 0
		}
		mg, ok := p.term.(*modelGroup)
		if !ok {
			return 1
		}
		n, known := size[mg]
		if known {
			return n
		}
		size[mg] = 1 // (a cycle: another check's)
		n = 1
		for _, sub := range mg.particles {
			n = min(n+of(sub), maxModelSize+1)
		}
		size[mg] = n
		return n
	}
	for _, ct := range c.allCTs {
		c.sch.poll()
		if of(ct.particle) > maxModelSize {
			return fmt.Errorf("%w: the content model of a complex type (%s) has more than %d particles", ErrUnsupported, ct.name, maxModelSize)
		}
	}
	return nil
}
