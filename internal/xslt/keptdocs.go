package xslt

import (
	"sync"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// keptDocs keeps the trees of files the runs of one stylesheet read with fn:doc and
// document(), code lists and translations as a rule, from the second run that asks
// for a file on. Nobody writes to such a tree, as to a Document's. An entry holds as
// long as neither the file nor one its DTD names has changed, and only for a run that
// may read them all.
type keptDocs struct {
	mu   sync.Mutex
	docs map[keptKey]*keptDoc
	size int64
}

type keptKey struct {
	path  string
	space *spaceRules // what was stripped
	incl  bool        // with its inclusions done
}

type keptDoc struct {
	root   *xmltree.Node // nil for a file read once
	files  []string
	stamps string
	size   int64
}

const (
	maxKeptDocs = 64
	maxKeptSize = 4 << 20 // bytes of text
)

func (k *keptDocs) resolve(r *fileResolver, p string) (*xmltree.Node, bool) {
	key := keptKey{p, r.space, r.files.Includes()}
	k.mu.Lock()
	e := k.docs[key]
	k.mu.Unlock()
	switch {
	case e == nil:
		doc, ok := r.readDoc(p, r.files)
		if ok {
			k.put(key, &keptDoc{})
		}
		return doc, ok
	case e.root != nil:
		allowed := true
		for _, f := range e.files {
			allowed = allowed && r.files.Allowed(f)
		}
		if allowed && fileStamps(e.files) == e.stamps {
			r.docs[p] = e.root
			return e.root, true
		}
	}
	n, settled := &keptDoc{}, true
	log := &fsaccess.Log{
		File: func(path string) {
			s, ok := settledStamps([]string{path})
			n.files, n.stamps, settled = append(n.files, path), n.stamps+s, settled && ok
		},
		Read: func(b []byte) { n.size += int64(len(b)) },
	}
	doc, ok := r.readDoc(p, r.files.Logged(log))
	log.Close()
	if !ok || !settled || r.docs[p] != doc {
		return doc, ok
	}
	n.root = doc
	k.put(key, n)
	return doc, ok
}

// put files e unless there is no room for it.
func (k *keptDocs) put(key keptKey, e *keptDoc) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if old := k.docs[key]; old != nil {
		k.size -= old.size
		delete(k.docs, key)
	}
	switch {
	case e.size > maxKeptSize/2:
		return
	case k.docs == nil || len(k.docs) >= maxKeptDocs || k.size+e.size > maxKeptSize:
		// (A stylesheet that reads ever new documents, or more than there is room for.)
		k.docs, k.size = map[keptKey]*keptDoc{}, 0
	}
	k.docs[key] = e
	k.size += e.size
}
