// Package lazyre holds regular expressions that are compiled when they are first
// needed: at the start of a program each costs as much as thousands of lines of
// ordinary initialization, and most runs need none of them.
package lazyre

import (
	"regexp"
	"sync"
)

// New returns a function that compiles pattern once and returns the result. A
// pattern that is wrong panics at the first call.
func New(pattern string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
}
