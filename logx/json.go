package logx

import (
	"context"
	"io"
	"log/slog"
	"sync"
)

type jsonhandler struct {
	out           io.Writer
	option        *slog.HandlerOptions
	outHandler    slog.Handler
	levelWriters  map[slog.Level]io.Writer
	levelHandlers map[slog.Level]slog.Handler
}

type Option func(*jsonhandler)

// WithLevelWriter 为指定日志级别设置输出目标，按级别数值精确匹配。
// 未配置的级别写入 New 的默认 writer；w 为 nil 时丢弃该级别的日志。
// 同一级别配置多次时，最后一次生效；最低输出级别仍由 WithLevel 控制。
func WithLevelWriter(level slog.Level, w io.Writer) Option {
	return func(h *jsonhandler) {
		if h.levelWriters == nil {
			h.levelWriters = make(map[slog.Level]io.Writer)
		}
		writer := w
		if writer == nil {
			writer = io.Discard
		}
		h.levelWriters[level] = writer
	}
}

// WithLevel 设置最低输出级别，低于该级别的日志会被过滤；默认为 slog.LevelDebug。
func WithLevel(level slog.Level) Option { return func(h *jsonhandler) { h.option.Level = level } }

// WithAddSource 控制是否在日志中包含调用位置（文件、行号和函数名），默认关闭。
func WithAddSource(add bool) Option { return func(h *jsonhandler) { h.option.AddSource = add } }

// WithReplaceAttr 设置输出前的属性转换函数，可修改或删除日志属性。
// 函数的第一个参数是属性所在的分组路径；返回 slog.Attr{} 可删除该属性。
// fn 为 nil 时不转换属性，默认不设置转换函数。
func WithReplaceAttr(fn func([]string, slog.Attr) slog.Attr) Option {
	return func(h *jsonhandler) { h.option.ReplaceAttr = fn }
}

type lockedWriter struct {
	out io.Writer
	mu  *sync.Mutex
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func New(o io.Writer, opts ...Option) *jsonhandler {
	if o == nil {
		o = io.Discard
	}
	s := &jsonhandler{out: o, option: &slog.HandlerOptions{Level: slog.LevelDebug}}
	for _, v := range opts {
		v(s)
	}
	mu := &sync.Mutex{}
	s.outHandler = slog.NewJSONHandler(lockedWriter{s.out, mu}, s.option)
	s.levelHandlers = make(map[slog.Level]slog.Handler, len(s.levelWriters))
	for level, w := range s.levelWriters {
		s.levelHandlers[level] = slog.NewJSONHandler(lockedWriter{w, mu}, s.option)
	}
	return s
}

func (s *jsonhandler) Enabled(ctx context.Context, l slog.Level) bool {
	return s.outHandler.Enabled(ctx, l)
}

// Handle 根据日志的实际级别选择输出 handler，未配置时使用默认 handler。
func (s *jsonhandler) Handle(ctx context.Context, r slog.Record) error {
	if handler, ok := s.levelHandlers[r.Level]; ok {
		return handler.Handle(ctx, r)
	}
	return s.outHandler.Handle(ctx, r)
}
func (s *jsonhandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *s
	c.outHandler = s.outHandler.WithAttrs(attrs)
	c.levelHandlers = make(map[slog.Level]slog.Handler, len(s.levelHandlers))
	for level, handler := range s.levelHandlers {
		c.levelHandlers[level] = handler.WithAttrs(attrs)
	}
	return &c
}
func (s *jsonhandler) WithGroup(name string) slog.Handler {
	c := *s
	c.outHandler = s.outHandler.WithGroup(name)
	c.levelHandlers = make(map[slog.Level]slog.Handler, len(s.levelHandlers))
	for level, handler := range s.levelHandlers {
		c.levelHandlers[level] = handler.WithGroup(name)
	}
	return &c
}
