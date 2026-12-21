# webx

`webx` 为标准库 `net/http` 提供路由前缀、中间件、JSON 辅助函数和泛型处理器。

## 路由和中间件

```go
package main

import (
    "log"
    "net/http"

    "github.com/opentoys/pkg/net/webx"
)

func main() {
    mux := http.NewServeMux()
    api := webx.Prefix(mux, "/api") // 注册 /api/，转发时移除 /api

    api.HandleFunc("GET /users", webx.Chain(webx.Recovery())( // 匹配 GET /api/users
        func(w http.ResponseWriter, r *http.Request) {
            webx.SendList(w, []string{"Alice", "Bob"}, 2) // 返回列表和总数
        },
    ))

    log.Fatal(http.ListenAndServe(":8080", mux))
}
```

`Chain(a, b)` 按 `a → b → handler → b → a` 的顺序执行。`Recovery` 捕获 panic，调用 `SendError` 返回 HTTP 500 和通用错误；已写入的响应内容和状态码无法撤回。

```go
func addHeader(next http.HandlerFunc) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("X-Service", "users") // 在处理函数执行前设置响应头
        next(w, r)                           // 执行下一个中间件或处理函数
    }
}

handler := webx.Chain(webx.Recovery(), addHeader)(usersHandler) // usersHandler 是 http.HandlerFunc
```

## 解析请求

```go
var input struct {
    Name string `json:"name"`
}
if err := webx.ParseJsonBody(r, &input); err != nil { // 读取并解析一个 JSON 值，结束时关闭 r.Body
    http.Error(w, "invalid JSON", http.StatusBadRequest)
    return
}
webx.SendJson(w, input) // 使用解析结果
```

`ParseJsonBody` 不限制请求体大小；需要限制时，可在调用前使用 `http.MaxBytesReader` 包装 `r.Body`。

## JSON 响应和业务错误

```go
webx.SendJson(w, map[string]any{"name": "Alice"}) // 200：{"code":0,"msg":"ok","data":{"name":"Alice"}}
webx.SendList(w, []string{"Alice", "Bob"}, 2)     // 200：data 包含 items 和 total
webx.Ok(w)                                        // 200：{"code":0,"msg":"ok"}
webx.SendError(w, webx.NewErrcode(10001, "用户不存在")) // 200：{"code":10001,"msg":"用户不存在"}
webx.SendError(w, errors.New("database failed"))       // 500：返回通用消息，不暴露原始错误
```

`SendJson` 在 `data` 为 nil 时省略该字段。`SendError` 只有直接传入 `*Errcode` 才返回业务错误；包装后的错误按普通错误处理。`errors.Is` 可按 `Code` 比较业务错误：

```go
notFound := webx.NewErrcode(10001, "用户不存在")
err := fmt.Errorf("query user: %w", notFound)
if errors.Is(err, webx.NewErrcode(10001, "")) { // Code 相同即匹配
    // 处理用户不存在
}
```

`webx.Encode` 默认使用 `json.Encoder` 并关闭 HTML 转义，可在程序初始化时替换；响应函数不会返回编码错误。

## 泛型处理器

```go
type CreateUser struct {
    Name string `json:"name"`
}
type User struct {
    Name string `json:"name"`
}

mux.HandleFunc("POST /users", webx.Wrap(func(ctx context.Context, input CreateUser) (User, error) {
    request := webx.Request(ctx)       // 取得当前 *http.Request
    _ = request.Header.Get("X-Trace") // 可读取请求头等信息
    return User{Name: input.Name}, nil // 直接编码为 JSON，不套 SendJson 的响应结构
}))
```

`Wrap` 将业务函数转换为 `http.HandlerFunc`，`Wrapper[I, O]` 也可以直接作为 `http.Handler` 使用。请求体存在时，处理器最多读取 1 MiB，并将 JSON 解码到输入类型；读取失败或 JSON 无效时返回 HTTP 400。

输出为 `string` 时使用 `text/plain`，为 `[]byte` 时自动检测内容类型，为 `io.Reader` 时使用 `application/octet-stream`，其他类型直接编码为 JSON。业务函数返回错误时会以 HTTP 500 返回 `{"code":-1,"msg":"..."}`，其中包含原始错误文本；不要返回不应暴露给客户端的内部信息。

`Request(ctx)` 只能从 `Wrap` 或 `Wrapper` 传给业务函数的 context 中取得原请求；其他 context 会得到空的 `http.Request`。当前实现的原始字符串和字节请求体分支存在限制，建议使用结构体接收 JSON；空请求体也可能被当作无效 JSON。

## 打印已注册路由

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /users/{id}", handler)
api := webx.Prefix(mux, "/api")
api.HandleFunc("POST /users", handler)

if err := webx.PrintRoutes(os.Stdout, mux); err != nil { // 输出 GET /users/{id} 和 POST /api/users
    log.Print(err)
}
```

`PrintRoutes` 必须在路由注册结束后调用，不能与注册操作并发。它通过反射读取 Go 标准库的私有路由树，不支持 `GODEBUG=httpmuxgo121=1`；标准库内部结构变更可能导致不兼容。通过 `Prefix` 创建的子路由会递归展开并拼接完整前缀；其他方式包装的子路由无法自动展开。
