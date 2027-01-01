package xsd

// The determinism check on trees of particles and maps that upa.go replaced: the
// reference for it.

func upaUnfold(root *particle) (*particle, map[*particle]*particle) {
	u := upaUnfolder{budget: 1 << 17, active: map[*modelGroup]*particle{}}
	out := u.unfold(root)
	if u.budget <= 0 {
		return root, nil // budget exhausted: check the shared tree, as before
	}
	return out, u.twins
}

type upaUnfolder struct {
	budget int
	active map[*modelGroup]*particle
	twins  map[*particle]*particle // nil when no group was written out twice
}

// pair records the particles of b, a copy of a, as the twins of a's.
func (u *upaUnfolder) pair(a, b *particle, open map[*modelGroup]bool) {
	if first := u.twins[a]; first != nil {
		a = first
	}
	u.twins[b] = a
	ga, _ := a.term.(*modelGroup)
	gb, _ := b.term.(*modelGroup)
	if ga == nil || gb == nil || open[gb] {
		return
	}
	open[gb] = true
	for i := range min(len(ga.particles), len(gb.particles)) {
		u.pair(ga.particles[i], gb.particles[i], open)
	}
}

func (u *upaUnfolder) unfold(p *particle) *particle {
	if p == nil {
		return nil
	}
	if mg, ok := p.term.(*modelGroup); ok && p.max > 1 && p.min == p.max && u.active[mg] == nil {
		once := &particle{min: 1, max: 1, term: mg}
		a, b := u.unfold(once), u.unfold(once)
		if u.budget > 0 {
			if u.twins == nil {
				u.twins = map[*particle]*particle{}
			}
			u.pair(a, b, map[*modelGroup]bool{})
		}
		return &particle{min: 1, max: 1, term: &modelGroup{compositor: cSeq, particles: []*particle{a, b}}}
	}
	if u.budget <= 0 {
		return p
	}
	u.budget--
	np := &particle{min: p.min, max: p.max, term: p.term}
	mg, ok := p.term.(*modelGroup)
	if !ok {
		return np
	}
	if prev, on := u.active[mg]; on {
		return prev // cyclic group reference: keep the cycle
	}
	u.active[mg] = np
	defer delete(u.active, mg)
	nmg := &modelGroup{compositor: mg.compositor, particles: make([]*particle, 0, len(mg.particles))}
	np.term = nmg
	for _, sub := range mg.particles {
		nmg.particles = append(nmg.particles, u.unfold(sub))
	}
	return np
}

func (u *upaSets) first(p *particle, out *[]*particle, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return // a maxOccurs=0 particle matches nothing (particlesJd005/Jf005)
	}
	switch t := p.term.(type) {
	case *ElementDecl, *wildcard:
		*out = append(*out, p)
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		for _, sub := range t.particles {
			u.first(sub, out, seen)
			if t.compositor == cSeq && !u.nullable(sub) {
				break
			}
		}
		delete(seen, t)
	}
}

func (u *upaSets) last(p *particle, out *[]*particle, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return // a maxOccurs=0 particle matches nothing
	}
	switch t := p.term.(type) {
	case *ElementDecl, *wildcard:
		*out = append(*out, p)
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		if t.compositor == cSeq {
			for i := len(t.particles) - 1; i >= 0; i-- {
				u.last(t.particles[i], out, seen)
				if !u.nullable(t.particles[i]) {
					break
				}
			}
		} else {
			for _, sub := range t.particles {
				u.last(sub, out, seen)
			}
		}
		delete(seen, t)
	}
}
