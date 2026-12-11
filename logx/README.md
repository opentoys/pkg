# logx

```go
var all, debug, info, warnings, errors bytes.Buffer

handler := logx.New(&all, // 未单独配置的级别写入 all
    logx.WithLevel(slog.LevelDebug),              // 设置最低输出级别
    logx.WithLevelWriter(slog.LevelDebug, &debug), // DEBUG 单独输出
    logx.WithLevelWriter(slog.LevelInfo, &info),   // INFO 单独输出
    logx.WithLevelWriter(slog.LevelWarn, &warnings), // WARN 单独输出
    logx.WithLevelWriter(slog.LevelError, &errors), // ERROR 单独输出
)
logger := slog.New(handler)
logger.Debug("debug message") // 写入 debug
logger.Info("started")        // 写入 info
logger.Warn("slow request")   // 写入 warnings
logger.Error("request failed") // 写入 errors
logger.Log(context.Background(), slog.Level(2), "custom") // 未配置的级别写入 all
```

`WithLevelWriter` 按精确级别匹配，自定义级别需单独配置；传入 `nil` 会丢弃该级别的日志。重复配置同一级别时，以最后一个选项为准。
