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

## JSON 请求

```go
type CreateUser struct {
    Name string `json:"name"`
    Age  int    `json:"age"`
}
type User struct {
    ID   int    `json:"id"`
    Name string `json:"name"`
}

var result User
body, err := client.R().
    SetJSON(CreateUser{Name: "Alice", Age: 18}). // 设置 application/json 并编码结构体
    SetResult(&result).                          // 将 JSON 响应解码到 result
    Post(ctx, "https://example.com/users")      // 返回原始响应体
if err != nil {
    return err
}
_ = body
_ = result
```

## XML 请求

```go
type XMLUser struct {
    XMLName xml.Name `xml:"user"`
    Name    string   `xml:"name"`
}

var result XMLUser
body, err := client.R().
    SetXML(XMLUser{Name: "Alice"}).             // 设置 text/xml 并编码结构体
    SetResult(&result).                        // 响应 Content-Type 包含 xml 时按 XML 解码
    Post(ctx, "https://example.com/users.xml")
if err != nil {
    return err
}
_ = body
_ = result
```

示例需要导入 `encoding/xml`。`SetJSON` 和 `SetXML` 传入字符串、`[]byte` 或 `io.Reader` 时直接发送原始内容，不会再次编码。

## URL 编码表单

```go
body, err := client.R().
    SetFormData(map[string]string{ // 设置 application/x-www-form-urlencoded
        "username": "alice",
        "password": "example",
    }).
    Post(ctx, "https://example.com/login")
if err != nil {
    return err
}
_ = body
```

## Multipart 表单

```go
body, err := client.R().
    SetMultipart(map[string]string{ // 创建 multipart/form-data 文本字段
        "name": "Alice",
        "note": "hello",
    }).
    Post(ctx, "https://example.com/profile")
if err != nil {
    return err
}
_ = body
```

```go
body, err := client.R().
    SetMultipart(map[string]io.Reader{ // reader 的内容作为普通表单字段，不包含文件名
        "description": strings.NewReader("hello"),
    }).
    Post(ctx, "https://example.com/profile")
if err != nil {
    return err
}
_ = body
```

`SetMultipart` 也接受包含文件字段的 `*multipart.Form`。它会在内存中构造整个请求体，且当前实现会忽略字段读取、文件打开和复制错误。需要上传本地文件并检查错误时，可以自己构造 multipart 请求体：

```go
file, err := os.Open("avatar.png")
if err != nil {
    return err
}
defer file.Close()

var buf bytes.Buffer
form := multipart.NewWriter(&buf)
if err := form.WriteField("name", "Alice"); err != nil {
    return err
}
part, err := form.CreateFormFile("avatar", "avatar.png") // 设置文件字段和文件名
if err != nil {
    return err
}
if _, err := io.Copy(part, file); err != nil { // 显式处理文件读取错误
    return err
}
if err := form.Close(); err != nil {
    return err
}

body, err := client.R().
    SetHeader("Content-Type", form.FormDataContentType()). // 包含 multipart boundary
    SetBody(&buf).
    Post(ctx, "https://example.com/avatar")
if err != nil {
    return err
}
_ = body
```

以上示例需要按需导入 `bytes`、`io`、`mime/multipart`、`os` 和 `strings`。

## 请求头、查询参数和原始请求体

```go
body, err := client.R().
    SetHeaders(map[string]string{"Accept": "application/json", "X-App": "demo"}).
    SetHeader("X-Request-ID", "request-1").
    SetQueryParams(map[string]string{"page": "1", "size": "20"}).
    SetQueryParam("tag", "go").
    SetQueryParam("tag", "http"). // 同名参数会追加，最终包含两个 tag
    Get(ctx, "https://example.com/users?active=true")
if err != nil {
    return err
}
_ = body
```

```go
body, err := client.R().
    SetHeader("Content-Type", "text/plain; charset=utf-8").
    SetBody("hello"). // 也可以传入 []byte 或 io.Reader
    Do(ctx, http.MethodPut, "https://example.com/message")
if err != nil {
    return err
}
_ = body
```

`SetHeader` 和各类请求体设置会追加请求头；同一次请求应避免重复设置 `Content-Type`。`io.Reader` 和 `*bytes.Buffer` 在发送后可能已被读取，重复发送时应重新构造请求体。
