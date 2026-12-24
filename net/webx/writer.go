package webx

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"net/http"
)

var ErrHijackAfterWrite = errors.New("cannot hijack after response written")

type ResponseWriter struct {
	http.ResponseWriter
	body        bytes.Buffer
	statusCode  int
	wroteHeader bool
	cacheBody   bool
}

func NewResponseWriter(w http.ResponseWriter, cacheBody bool) *ResponseWriter {
	return &ResponseWriter{ResponseWriter: w, statusCode: http.StatusOK, cacheBody: cacheBody}
}

func (w *ResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.statusCode = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *ResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.cacheBody {
		_, _ = w.body.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

func (w *ResponseWriter) Body() []byte { return w.body.Bytes() }

func (w *ResponseWriter) StatusCode() int { return w.statusCode }

// Flush 支持流式响应
func (w *ResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		if !w.wroteHeader {
			w.WriteHeader(http.StatusOK)
		}
		f.Flush()
	}
}

// Hijack 支持 WebSocket 等协议升级
func (w *ResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if w.wroteHeader {
		return nil, nil, ErrHijackAfterWrite
	}
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("http.Hijacker not supported")
	}
	return h.Hijack()
}

// Push 支持 HTTP/2 Server Push
func (w *ResponseWriter) Push(target string, opts *http.PushOptions) error {
	p, ok := w.ResponseWriter.(http.Pusher)
	if !ok {
		return http.ErrNotSupported
	}
	return p.Push(target, opts)
}

func (w *ResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
