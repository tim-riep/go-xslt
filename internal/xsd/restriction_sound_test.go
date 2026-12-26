package xsd

import "testing"

// plainModel reports whether a generated model could stand in a schema: no
// particle without occurrences (it would be no component), no group within an
// xs:all, and unique particle attribution by the rules of XSD 1.0, under which
// a wildcard does not compete with an element.
func plainModel(s *Schema, p *particle) bool {
	var walk func(p *particle, inAll bool) bool
	walk = func(p *particle, inAll bool) bool {
		if p.max == 0 {
			return false
		}
		mg, ok := p.term.(*modelGroup)
		if !ok {
			return true
		}
		if inAll || mg.compositor == cAll && (p.min > 1 || p.max != 1) {
			return false
		}
		for _, sub := range mg.particles {
			if !walk(sub, mg.compositor == cAll) {
				return false
			}
		}
		return true
	}
	return walk(p, false) && checkUPA(&Schema{elements: s.elements, substMembers: s.substMembers, version: Version10}, p) == nil
}

// regroup writes the particles of r in another way: the base that r might be
// a restriction of has them in a group of another kind, optional, or two of
// them as one wildcard.
func (g *modelGen) regroup(r *particle) *particle {
	mg, ok := r.term.(*modelGroup)
	if !ok {
		return r
	}
	b := &modelGroup{compositor: compositor(g.r.Intn(3))}
	loose := g.r.Intn(2) == 0
	for _, p := range mg.particles {
		q := *p
		if sub, ok := p.term.(*modelGroup); ok && g.r.Intn(2) == 0 {
			for _, p := range sub.particles {
				q := *p
				q.min = 0
				b.particles = append(b.particles, &q)
			}
			continue
		}
		if loose {
			q.min = 0
		}
		if g.r.Intn(4) == 0 {
			q.term = &wildcard{process: "skip", nsMode: "any"}
		}
		b.particles = append(b.particles, &q)
	}
	if g.r.Intn(3) == 0 {
		b.particles = append(b.particles, &particle{min: 0, max: 1 + g.r.Intn(2), term: g.decls[g.names[g.r.Intn(4)]]})
	}
	p := &particle{min: min(r.min, 1), max: 1, term: b}
	if b.compositor != cAll && g.r.Intn(2) == 0 {
		p.max = r.max
		if b.compositor == cChoice {
			p.max = unbounded
		}
	}
	return p
}

// vary returns p with its groups occurring once and an empty sequence here and
// there.
func (g *modelGen) vary(p *particle) *particle {
	mg, ok := p.term.(*modelGroup)
	if !ok {
		return p
	}
	ng := &modelGroup{compositor: mg.compositor}
	for _, sub := range mg.particles {
		sub = g.vary(sub)
		if _, ok := sub.term.(*modelGroup); ok {
			one := *sub
			one.min, one.max = 1, 1
			sub = &one
		}
		ng.particles = append(ng.particles, sub)
		if mg.compositor != cAll && g.r.Intn(6) == 0 {
			ng.particles = append(ng.particles, &particle{min: 1, max: 1, term: &modelGroup{compositor: cSeq}})
		}
	}
	q := *p
	q.term = ng
	return &q
}

// TestParticleRestrictionIsSound compares the two ways to judge a restriction
// of content. What Particle Valid (Restriction) of XSD 1.0 (§3.9.6) allows, and
// what the particles are compared for in 1.1, must be a restriction by what the
// models match (1.1 §3.4.6.4 clause 1): every sequence of elements the derived
// model takes is one the base takes. The other direction does not hold, for 1.0
// forbids many a pair that would be harmless.
func TestParticleRestrictionIsSound(t *testing.T) {
	for _, v := range []Version{Version10, Version11} {
		g := newModelGen(7)
		accepted, refused, restricts := 0, 0, 0
		s := &Schema{elements: g.s.elements, substMembers: g.s.substMembers, version: v}
		s11 := &Schema{elements: g.s.elements, substMembers: g.s.substMembers, version: Version11}
		for round := 0; round < 24_000; round++ {
			var r *particle
			if g.r.Intn(3) != 0 {
				r = &particle{min: 1, max: 1, term: g.group(1)}
				if g.r.Intn(3) == 0 {
					g.bounds(r)
				}
			} else {
				r = g.model()
			}
			if g.r.Intn(2) == 0 {
				r = g.vary(r)
			}
			b := r
			if g.r.Intn(2) == 0 {
				b = g.regroup(r)
			}
			if !plainModel(s, r) || !plainModel(s, b) {
				continue
			}
			for i := g.r.Intn(4); i > 0; i-- {
				if x := g.loosen(b); plainModel(s, x) {
					b = x
				}
			}
			verdict := (&restrictionChecker{sch: s11}).contentSubset(r, nil, b, nil)
			ok := (&restrictionChecker{sch: s}).particleRestrictsOK(r, b)
			switch {
			case ok && verdict == subsetNo:
				t.Errorf("%s: %s is accepted as a restriction of %s", v, showModel(r), showModel(b))
			case ok:
				accepted++
			default:
				refused++
			}
			if verdict == subsetYes {
				restricts++
			}
		}
		t.Logf("%s: %d accepted, %d refused, %d restrictions by what they match", v, accepted, refused, restricts)
		if accepted < 1000 || refused < 1000 {
			t.Error("the models say too little")
		}
	}
}

// Two particles of a restriction may share one member of the xs:all they
// restrict only if its occurrences are enough for both.
func TestAllMembersShared(t *testing.T) {
	restr := func(base, derived string) string {
		return ruleCT("B", ruleAll(base)) + ruleCT("D", ruleRestr("t:B", derived))
	}
	runSchemaRules(t, []schemaRule{
		{"twice-one", verBoth, restr(ruleAOpt+ruleBOpt, ruleSeq(ruleA+ruleA)), "!", nil},
		{"once", verBoth, restr(ruleAOpt+ruleBOpt, ruleSeq(ruleB+ruleA)), "", nil},
	})
	group := func(body string) string { return `<group name="g">` + body + `</group>` }
	for _, tc := range []struct{ name, body, want string }{
		{"wildcard-overrun", ruleAll(`<element name="a" minOccurs="3" maxOccurs="5"/><element name="b" minOccurs="1" maxOccurs="2"/>`), "src-redefine.6.2.2"},
		{"wildcard-shared", ruleAll(`<element name="a" minOccurs="2" maxOccurs="3"/><element name="b" minOccurs="1" maxOccurs="2"/>`), ""},
	} {
		dir, main := ruleFiles(t, []string{"a.xsd", `<redefine schemaLocation="b.xsd">` + group(tc.body) + `</redefine>`,
			"b.xsd", group(ruleAll(`<any minOccurs="0" maxOccurs="5" processContents="lax"/>`))})
		runSchemaRule(t, schemaRule{tc.name, ver11, "", tc.want, nil}, main, dir)
	}
}
