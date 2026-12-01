# httpx

`httpx` 封装标准库 HTTP 客户端，提供链式请求设置、前后回调和响应解析。

```go
import "github.com/opentoys/pkg/net/httpx"
```

## 发送请求

```go
client := httpx.New()

var result struct {
    Name string `json:"name"`
}
body, err := client.R().
    SetHeader("Accept", "application/json").
    SetQueryParam("id", "42").
    SetResult(&result).
    Get(ctx, "https://example.com/users")
if err != nil {
    return err
}
_ = body   // 原始响应体
_ = result // 解析后的响应
```

示例中的 `ctx` 是调用方提供的 `context.Context`。`R()` 创建独立的请求设置，并复制客户端上已设置的请求头、查询参数和回调；请求体和解析目标需要在每个请求上设置。配置完成后再并发调用 `R()`，不要并发修改同一个请求对象。

## 请求设置

- `SetHeader`、`SetHeaders`：添加请求头；重复设置同名头会追加值。
- `SetQueryParam`、`SetQueryParams`：添加查询参数；重复参数会保留。
- `SetBody`：设置字符串、字节切片、`io.Reader` 或待序列化的值。普通值默认编码为 JSON；请求头的 `Content-Type` 包含 `xml` 时编码为 XML。
- `SetJSON`、`SetXML`：设置请求内容类型和请求体。字符串、字节切片和 reader 按原始内容发送。
- `SetFormData`：设置 URL 编码表单。
- `SetMultipart`：接受 `map[string]string`、`map[string]io.Reader` 或 `*multipart.Form`，在内存中构造 multipart 表单。读取或打开文件的错误目前不会返回给调用方。
- `SetResult`：为 `Do`、`Get` 或 `Post` 指定解码目标；响应 `Content-Type` 包含 `xml` 时按 XML 解码，否则按 JSON 解码。

## 响应和资源管理

`Do`、`Get`、`Post` 返回完整响应体的字节切片，并自动关闭响应体。它们不会因为 HTTP 状态码是 4xx 或 5xx 而返回错误，且会将整个响应读入内存。

需要检查状态码或自行流式读取时，使用 `Response` 并关闭响应体：

```go
resp, err := client.R().Response(ctx, http.MethodGet, "https://example.com/users")
if err != nil {
    return err
}
defer resp.Body.Close()

if resp.StatusCode != http.StatusOK {
    return fmt.Errorf("unexpected status: %s", resp.Status)
}
```

此示例还需导入 `fmt` 和 `net/http`。`Response` 不执行 `SetResult` 的解码。

## 客户端和回调

```go
client := httpx.New(httpx.WithClient(&http.Client{
    Timeout: 5 * time.Second,
}))
client.BeforeRequest(func(req *http.Request) error {
    req.Header.Set("X-Request-ID", "request-1")
    return nil
})
client.AfterResponse(func(resp *http.Response) error {
    return nil
})
```

示例还需导入 `net/http` 和 `time`。默认客户端没有整体超时时间，可通过 `WithClient` 或请求的 context 设置。回调返回错误会中止处理；响应回调返回错误时，响应体由库关闭。

`WithLogger` 接受实现 `Infof(context.Context, string, ...any)` 的日志器，记录请求方法、响应状态码和耗时。
