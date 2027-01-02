package xslt

import (
	"bytes"
	"slices"
	"strings"
	"sync"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// nestedSheets keeps the stylesheets the calls of fn:transform in one stylesheet
// have compiled, the one used last first, for the next call: in a loop, or in the
// next run. It belongs to the calling stylesheet, never to the process. An entry
// answers only for the same text, place and static parameters, as long as no file
// that was read for it has changed or appeared, and for a caller who may read the
// same files.
type nestedSheets struct {
	mu   sync.Mutex
	list []*nestedSheet
}

type nestedSheet struct {
	src, path, statics string
	guard              *fsaccess.Guard
	files              []string
	stamps             string
	ss                 *Stylesheet
}

const maxNestedSheets = 8

func (n *nestedSheets) find(src, path, statics string, guard *fsaccess.Guard) *Stylesheet {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, e := range n.list {
		if e.path != path || e.statics != statics || e.src != src || !e.guard.Same(guard) {
			continue
		}
		n.list = slices.Delete(n.list, i, i+1)
		for _, f := range e.files {
			if !guard.Allowed(f) {
				return nil // (a link that leads somewhere else now)
			}
		}
		if fileStamps(e.files) != e.stamps {
			return nil
		}
		n.list = slices.Insert(n.list, 0, e)
		return e.ss
	}
	return nil
}

func (n *nestedSheets) keep(e *nestedSheet) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.list = slices.Insert(n.list, 0, e)
	if len(n.list) > maxNestedSheets {
		clear(n.list[maxNestedSheets:])
		n.list = n.list[:maxNestedSheets]
	}
}

// compile is the stylesheet with the text src, from selfPath, compiled now or by an
// earlier call.
func (host *xfHost) compile(src, selfPath string, statics map[string]string, cache bool) (*Stylesheet, error) {
	o := CompileOptions{Files: host.files, Features: host.feat}
	if host.budget != nil {
		o.Context = host.budget.ctx
	}
	if !cache || host.files.Virtual() || host.nested == nil || readsClock([]byte(src)) {
		return compileModule(src, fileuri.Dir(selfPath), selfPath, statics, host.packages, nil, o)
	}
	key := ""
	if len(statics) > 0 {
		names := make([]string, 0, len(statics))
		for k := range statics {
			names = append(names, k)
		}
		slices.Sort(names)
		var b strings.Builder
		for _, k := range names {
			b.WriteString(k + "\x00" + statics[k] + "\x00")
		}
		key = b.String()
	}
	if ss := host.nested.find(src, selfPath, key, host.files); ss != nil {
		return ss, nil
	}
	e, clock := &nestedSheet{src: src, path: selfPath, statics: key, guard: host.files}, false
	settled := true
	log := &fsaccess.Log{
		File: func(path string) {
			e.files = append(e.files, path)
			s, ok := settledStamps([]string{path})
			e.stamps += s
			settled = settled && ok
		},
		Read: func(b []byte) { clock = clock || readsClock(b) },
	}
	o.Files = host.files.Logged(log)
	ss, err := compileModule(src, fileuri.Dir(selfPath), selfPath, statics, host.packages, nil, o)
	log.Close()
	if err != nil {
		return nil, err
	}
	ss.files = host.files
	if settled && !clock && !log.Other && ss.pkgs == nil {
		e.ss = ss
		host.nested.keep(e)
	}
	return ss, nil
}

// readsClock reports whether a static expression of the module may ask for the
// current date or time, so that the stylesheet is another one at another time.
func readsClock(module []byte) bool {
	for rest := module; ; {
		i := bytes.Index(rest, []byte("current-"))
		if i < 0 {
			return false
		}
		from, to := bytes.LastIndexByte(rest[:i], '<')+1, bytes.IndexByte(rest[i:], '<')
		if to < 0 {
			to = len(rest) - i
		}
		tag := rest[from : i+to]
		if bytes.Contains(tag, []byte("use-when")) || bytes.Contains(tag, []byte("static")) || bytes.Contains(tag, []byte("_")) {
			return true
		}
		rest = rest[i+len("current-"):]
	}
}
