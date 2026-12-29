// Package slab makes objects that live as long as each other in blocks: one
// allocation for many. It is for what a compiled stylesheet consists of, whose
// parts are all kept or all dropped; an object taken from a slab keeps its whole
// block alive.
package slab

// Of hands out values of one type. The zero value is ready.
type Of[T any] struct {
	free []T
	size int
}

// The blocks grow from the first to the last size, so that a small stylesheet
// does not pay for a large one.
const firstBlock, lastBlock = 4, 64

// New is new(T).
func (s *Of[T]) New() *T {
	if len(s.free) == 0 {
		s.grow()
	}
	p := &s.free[0]
	s.free = s.free[1:]
	return p
}

// List is make([]T, n), which cannot grow in place.
func (s *Of[T]) List(n int) []T {
	if n > len(s.free) {
		if n > lastBlock/4 {
			return make([]T, n)
		}
		for s.size < n {
			s.size = max(2*s.size, firstBlock)
		}
		s.grow()
	}
	l := s.free[:n:n]
	s.free = s.free[n:]
	return l
}

func (s *Of[T]) grow() {
	s.size = min(max(2*s.size, firstBlock), lastBlock)
	s.free = make([]T, s.size)
}
