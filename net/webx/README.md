# webx

`webx` 为标准库 `net/http` 提供中间件、路由前缀和 JSON 响应辅助函数。

```go
import "github.com/opentoys/pkg/net/webx"
```

## 路由和中间件

```go
mux := http.NewServeMux()
api := webx.Prefix(mux, "/api")
api.HandleFunc("GET /users", webx.Chain(webx.Recovery())(
    func(w http.ResponseWriter, r *http.Request) {
        webx.SendList(w, []string{"Alice", "Bob"}, 2)
    },
))

err := http.ListenAndServe(":8080", mux)
```

示例需要导入 `net/http`。请求路径为 `/api/users`；`Prefix` 将前缀注册到父路由，并在转交子路由前移除前缀。`Chain(a, b)` 的执行顺序为 `a`、`b`、处理函数，再依次返回。

`Recovery` 捕获处理函数的 panic 并通过 `SendError` 返回通用错误。若处理函数已开始写入响应，HTTP 状态码和已发送内容无法撤回。

## JSON 响应

- `SendJson(w, data)`：HTTP 200，响应形如 `{"code":0,"msg":"ok","data":...}`；空数据可能被省略。
- `SendList(w, items, total)`：将数据包装为 `data.items` 和 `data.total`。
- `Ok(w)`：HTTP 200，返回 `{"code":0,"msg":"ok"}`。
- `SendError(w, err)`：直接传入 `*Errcode` 时返回 HTTP 200 和指定业务码、消息；其他错误返回 HTTP 500 和通用消息，不向客户端暴露原始错误。

```go
webx.SendError(w, webx.NewErrcode(10001, "用户不存在"))
```

`Errcode` 实现了 `error` 和 `Is`，可使用 `errors.Is` 按业务码比较。`SendError` 只对直接传入的 `*Errcode` 使用业务错误响应；包装后的错误会作为普通错误处理。`Encode` 默认使用 `json.Encoder`，可由调用方替换；上述响应函数不返回编码错误。
