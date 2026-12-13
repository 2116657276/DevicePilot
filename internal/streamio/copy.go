// Package streamio shares scratch space across uploads and object verification.
package streamio

import (
	"io"
	"sync"
)

var buffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}

// CopyAtMost streams up to limit bytes. Callers check the count against the
// expected object size or use limit+1 to detect oversized uploads.
func CopyAtMost(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	r := io.LimitReader(src, limit)
	if from, ok := dst.(io.ReaderFrom); ok {
		return from.ReadFrom(r)
	}
	buf := buffers.Get().(*[64 << 10]byte)
	n, err := io.CopyBuffer(dst, r, buf[:])
	clear(buf[:])
	buffers.Put(buf)
	return n, err
}
