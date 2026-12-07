package transfer

import (
	"errors"
	"fmt"
	"io"
)

// MaxJSONBytes bounds the complete JSON document before any ZIP, gzip or
// encryption layer. Individual producers may use a smaller limit.
const MaxJSONMiB = 500
const MaxJSONBytes = MaxJSONMiB << 20

var ErrJSONTooLarge = errors.New("JSON payload exceeds size limit")

type jsonSizeLimitError int

func (e jsonSizeLimitError) Error() string {
	return fmt.Sprintf("JSON payload exceeds %d bytes (%d MiB)", int(e), int(e)>>20)
}

func (e jsonSizeLimitError) Unwrap() error { return ErrJSONTooLarge }

func NewJSONWriter(dst io.Writer, maxBytes int) io.Writer {
	maxBytes = min(maxBytes, MaxJSONBytes)
	return &sizeLimitWriter{dst: dst, remaining: int64(maxBytes), limitErr: jsonSizeLimitError(maxBytes)}
}

func NewJSONReader(src io.Reader) io.Reader {
	return &sizeLimitReader{src: src, remaining: MaxJSONBytes, limitErr: jsonSizeLimitError(MaxJSONBytes)}
}

type sizeLimitWriter struct {
	dst       io.Writer
	remaining int64
	limitErr  error
}

func (w *sizeLimitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, w.limitErr
	}
	n, err := w.dst.Write(p)
	w.remaining -= int64(n)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

type sizeLimitReader struct {
	src       io.Reader
	remaining int64
	limitErr  error
}

func (r *sizeLimitReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var probe [1]byte
		n, err := r.src.Read(probe[:])
		if n > 0 {
			return 0, r.limitErr
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.src.Read(p)
	r.remaining -= int64(n)
	return n, err
}
