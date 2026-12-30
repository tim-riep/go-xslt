package engine

import (
	"context"
	"io"
	"os"
	"strings"
	"time"
)

// TransformFromReader is Transform with the source document read from src
// instead of taken from req.Source (which is ignored). A caller already
// holding the source as an io.Reader — a file, a network body — would
// otherwise have to materialize it into a string themselves before calling
// Transform, which costs a copy on top of whatever io.ReadAll itself
// allocates: ReadAll's own growing buffer, then another full copy for the
// []byte->string conversion. Reading src into a strings.Builder and taking
// its String() needs only the one buffer — Builder.String() is a zero-copy
// view of it — so this avoids that second copy entirely.
//
// Like Transform it never panics: an internal panic, or a read error from
// src, becomes an error diagnostic.
func TransformFromReader(src io.Reader, req Request) Result {
	return TransformFromReaderContext(context.Background(), src, req)
}

// TransformFromReaderContext is TransformFromReader that stops when ctx is done. A
// read that blocks is not interrupted: that is up to src.
func TransformFromReaderContext(ctx context.Context, src io.Reader, req Request) (res Result) {
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			res.Diagnostics = append(res.Diagnostics, panicDiag(r, "run", "internal engine error: "))
		}
		res.DurationMs = time.Since(start).Milliseconds()
	}()

	var sb strings.Builder
	sb.Grow(sizeOf(src))
	if _, err := io.Copy(&sb, src); err != nil {
		return Result{Diagnostics: []Diagnostic{{
			Severity: SeverityError,
			Code:     "IO",
			Phase:    "read",
			Message:  "reading source: " + err.Error(),
		}}}
	}
	req.Source = sb.String()
	return run(ctx, req)
}

// sizeOf is the number of bytes src still has, 0 if it does not say: the buffer then need
// not grow, which would copy the text several times.
func sizeOf(src io.Reader) int {
	n := int64(0)
	switch r := src.(type) {
	case interface{ Len() int }: // bytes.Reader, bytes.Buffer, strings.Reader
		n = int64(r.Len())
	case *os.File:
		if st, err := r.Stat(); err == nil && st.Mode().IsRegular() {
			if at, err := r.Seek(0, io.SeekCurrent); err == nil {
				n = st.Size() - at
			}
		}
	}
	return int(max(0, min(n, 1<<30)))
}
