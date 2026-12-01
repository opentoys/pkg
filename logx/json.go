package logx

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
)

type jsonhandler struct {
	Out        io.Writer
	Err        io.Writer
	Option     *slog.HandlerOptions
	encode     func(io.Writer, any) error
	outHandler slog.Handler
	errHandler slog.Handler
}

type Option func(*jsonhandler)

func WithErrorWriter(w io.Writer) Option { return func(h *jsonhandler) { h.Err = w } }
func WithLevel(level slog.Level) Option  { return func(h *jsonhandler) { h.Option.Level = level } }
func WithAddSource(add bool) Option      { return func(h *jsonhandler) { h.Option.AddSource = add } }
func WithReplaceAttr(fn func([]string, slog.Attr) slog.Attr) Option {
	return func(h *jsonhandler) { h.Option.ReplaceAttr = fn }
}
func WithEncode(fn func(io.Writer, any) error) Option { return func(h *jsonhandler) { h.encode = fn } }

type encodeWriter struct {
	out    io.Writer
	encode func(io.Writer, any) error
	mu     *sync.Mutex
}

func (w encodeWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.encode == nil {
		return w.out.Write(p)
	}
	var value any
	if err := json.Unmarshal(p, &value); err != nil {
		return 0, err
	}
	if err := w.encode(w.out, value); err != nil {
		return 0, err
	}
	return len(p), nil
}

func New(o io.Writer, opts ...Option) *jsonhandler {
	if o == nil {
		o = io.Discard
	}
	s := &jsonhandler{Out: o, Option: &slog.HandlerOptions{Level: slog.LevelDebug}}
	for _, v := range opts {
		v(s)
	}
	if s.Err == nil {
		s.Err = s.Out
	}
	mu := &sync.Mutex{}
	s.outHandler = slog.NewJSONHandler(encodeWriter{s.Out, s.encode, mu}, s.Option)
	s.errHandler = slog.NewJSONHandler(encodeWriter{s.Err, s.encode, mu}, s.Option)
	return s
}

func (s *jsonhandler) Enabled(ctx context.Context, l slog.Level) bool {
	return s.outHandler.Enabled(ctx, l)
}
func (s *jsonhandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level == slog.LevelError {
		return s.errHandler.Handle(ctx, r)
	}
	return s.outHandler.Handle(ctx, r)
}
func (s *jsonhandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *s
	c.outHandler = s.outHandler.WithAttrs(attrs)
	c.errHandler = s.errHandler.WithAttrs(attrs)
	return &c
}
func (s *jsonhandler) WithGroup(name string) slog.Handler {
	c := *s
	c.outHandler = s.outHandler.WithGroup(name)
	c.errHandler = s.errHandler.WithGroup(name)
	return &c
}
