package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// mergeSets is l intersect r, or l except r, for two sets in document order
// (xmltree.Ascending). The result is a part of l itself, its capacity cut,
// when it is all in one piece there.
func mergeSets(l, r NodeSet, intersect bool) NodeSet {
	// Only the nodes of l from r's first to r's last can be in r.
	lo, sameTree := xmltree.CountBefore(l, r[0])
	if !sameTree {
		if intersect {
			return nil
		}
		return l[:len(l):len(l)]
	}
	hi, _ := xmltree.CountBefore(l, r[len(r)-1])
	if hi < len(l) && l[hi] == r[len(r)-1] {
		hi++
	}
	if hi <= lo {
		if intersect {
			return nil
		}
		return l[:len(l):len(l)]
	}
	at, _ := xmltree.CountBefore(r, l[lo])
	r = r[at:]
	// in is a run of l[lo:hi] in r, and one of nodes not in it.
	var out NodeSet
	from, to := 0, 0 // out is l[from:to] as long as it is nil
	add := func(a, b int) {
		switch {
		case a == b:
		case out != nil:
			out = append(out, l[a:b]...)
		case from == to:
			from, to = a, b
		case to == a:
			to = b
		default:
			out = append(append(make(NodeSet, 0, to-from+b-a+(b-a)/2), l[from:to]...), l[a:b]...)
		}
	}
	if !intersect {
		add(0, lo)
	}
	for i := lo; i < hi; {
		start := i
		for i < hi && len(r) > 0 && l[i] == r[0] {
			i, r = i+1, r[1:]
		}
		if intersect {
			add(start, i)
		}
		if start = i; i == hi {
			break
		}
		// l[i] is not r[0]: pass over what comes before the other.
		for len(r) > 0 && r[0].Before(l[i]) {
			r = r[1:]
		}
		for i < hi && (len(r) == 0 || l[i] != r[0] && !r[0].Before(l[i])) {
			i++
		}
		if !intersect {
			add(start, i)
		}
	}
	if !intersect {
		add(hi, len(l))
	}
	if out == nil && from < to {
		out = l[from:to:to]
	}
	return out
}

// ascending is xmltree.Ascending; a large set looked at last, or a part of
// it, is not looked through again.
func (s *ArgStack) ascending(ns NodeSet) bool {
	if s == nil || s.treesReused || len(ns) < growMin {
		return xmltree.Ascending(ns)
	}
	if within(s.rising[0], ns) {
		return true
	}
	if within(s.rising[1], ns) {
		s.rising[0], s.rising[1] = s.rising[1], s.rising[0]
		return true
	}
	if !xmltree.Ascending(ns) {
		return false
	}
	s.rising[1], s.rising[0] = s.rising[0], ns
	return true
}

// uniteSets is l union r for two sets of one tree in document order. It is
// the larger one itself, its capacity cut, when that holds all of the other.
func uniteSets(l, r NodeSet) NodeSet {
	if len(l) < len(r) {
		l, r = r, l
	}
	var out NodeSet
	from, at := 0, 0 // l[from:at] is still to be put into out
	far := len(l) > 16*len(r)
	for _, n := range r {
		if far {
			k, _ := xmltree.CountBefore(l[at:], n)
			at += k
		} else {
			for at < len(l) && l[at].Before(n) {
				at++
			}
		}
		if at < len(l) && l[at] == n {
			continue
		}
		if out == nil {
			out = make(NodeSet, 0, len(l)+len(r))
		}
		out = append(append(out, l[from:at]...), n)
		from = at
	}
	if out == nil {
		return l[:len(l):len(l)]
	}
	return append(out, l[from:]...)
}
