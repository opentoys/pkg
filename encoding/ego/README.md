# ego

`ego` 是基于 Go 标准库的 EJS 风格模板引擎，支持预编译模板、条件、循环、子模板、Go 函数、管道表达式和 `io.Writer` 输出。

```go
import "github.com/opentoys/pkg/encoding/ego"
```

## 快速开始

```go
package main

import (
    "log"
    "os"
    "strings"

    "github.com/opentoys/pkg/encoding/ego"
)

func main() {
    engine := ego.New(ego.FuncMap{
        "upper": strings.ToUpper, // 注册模板中可调用的 Go 函数
    })

    err := engine.Parse("users", `
<h1><%= upper(title) %></h1>
<% if (show) { %>
<ul>
<% for (const user of users) { %>
  <li><%= loop.index + 1 %>. <%= user.Name %></li>
<% } %>
</ul>
<% } %>`)
    if err != nil {
        log.Fatal(err)
    }

    data := map[string]any{
        "title": "users",
        "show":  true,
        "users": []struct{ Name string }{{Name: "Alice"}, {Name: "Bob"}},
    }
    if err := engine.RenderTo(os.Stdout, "users", data); err != nil {
        log.Fatal(err)
    }
}
```

## 模板语法

```html
<%= name %>                       <%# HTML 字符转义后输出 %>
<%- trustedHTML %>                <%# 原样输出可信 HTML %>
<%%= name %>                      <%# 输出字面量 <%= name %> %>
<% let total = price * count %>    <%# 声明局部变量 %>
<%= name | trim($) | upper($) %>  <%# 按顺序调用已注册函数 %>
<% if (enabled) { %>启用<% } else { %>停用<% } %>
<% for (const user of users) { %>
  <%= loop.index %>: <%= user.Name %>
<% } %>
<%- include("header.html") %>     <%# 子模板继承当前作用域 %>
<%- include("row.html", user) %>  <%# 向子模板传入指定数据 %>
```

数据可使用字符串键的 map、结构体或结构体指针；结构体字段区分大小写，不使用 JSON tag 重命名。循环支持数组和切片。`loop.index` 从 0 开始，还可使用 `loop.length`、`loop.first` 和 `loop.last`。

## 编译与渲染

```go
engine := ego.New()
if err := engine.Parse("greeting", "<p><%= name %></p>"); err != nil { // 编译字符串模板
    return err
}

data := map[string]any{"name": "<Alice>"}
text, err := engine.RenderString("greeting", data) // 返回 "<p>&lt;Alice&gt;</p>"
if err != nil {
    return err
}
_ = text

if err := engine.Render(w, "greeting", data); err != nil { // 渲染成功后写入 io.Writer
    return err
}
if err := engine.RenderTo(w, "greeting", data); err != nil { // 直接写入 io.Writer
    return err
}
```

`Render` 先在内存中完成模板渲染；模板执行失败时不会写入内容，最终写入出错时仍可能发生部分写入。`RenderTo` 直接输出，发生渲染或写入错误时可能已写出部分内容。`RenderString` 返回完整字符串。

## 管道函数

```go
engine := ego.New(ego.FuncMap{
    "trim":  strings.TrimSpace,
    "upper": strings.ToUpper,
    "add":   ego.Native2(func(a, b int) int { return a + b }),
})
if err := engine.Parse("pipe", `<%= name | trim($) | upper($) %>: <%= 10 | add($, 5) %>`); err != nil {
    return err
}
result, err := engine.RenderString("pipe", map[string]any{"name": " alice "}) // ALICE: 15
```

`|` 从左到右连接函数调用，`$` 表示上一阶段的结果，可以出现在参数的任意位置或多次出现；不会自动添加参数。函数仍通过 `FuncMap` 注册，`||` 仍是逻辑或。详见 [管道函数](USAGE.md#管道函数)。

## 文件系统与子模板

```go
//go:embed templates/*.html
var templates embed.FS

engine := ego.New()
if err := engine.ParseFS(templates, "templates/*.html"); err != nil { // 名称保留路径
    return err
}
if err := engine.Render(w, "templates/index.html", data); err != nil {
    return err
}
```

```html
<!-- templates/index.html -->
<h1><%= title %></h1>
<% for (const user of users) { %>
  <%- include("templates/user.html", user) %>
<% } %>
```

```html
<!-- templates/user.html：以传入的 user 作为数据 -->
<p><%= Name %></p>
```

`ParseFS` 接受 `fs.FS` 和一个或多个 glob 模式；也可使用 `os.DirFS`。使用 `include` 时，子模板名称必须与 `Parse` 或 `ParseFS` 注册的名称一致。若批量解析中途失败，之前已成功解析的模板仍会保留。

## 注册 Go 函数

```go
engine := ego.New(ego.FuncMap{
    "upper": strings.ToUpper, // 普通 Go 函数
    "join": func(parts ...string) string { return strings.Join(parts, ", ") },
    "add": ego.Native2(func(a, b int) int { return a + b }), // 固定参数适配器
    "sum": ego.NativeFunc(func(args []ego.Value) (ego.Value, error) {
        var total float64
        for _, arg := range args {
            n, ok := arg.Float64()
            if !ok {
                return ego.Value{}, fmt.Errorf("sum: expected number")
            }
            total += n
        }
        return ego.FloatValue(total), nil
    }),
})
```

```html
<%= upper("hello") %>
<%= join("Go", "ego") %>
<%= add(1, 2) %>
<%= sum(1, 2, 3) %>
<%= sum(100, numbers...) %>
```

`ego.New` 内置 `len` 和 `str`，也可通过 `FuncMap` 注册普通函数、可变参数函数、`NativeFunc`、`Native` 及 `Native0`～`Native3` / `Native0E`～`Native3E`。`NativeFunc` 的参数切片仅在回调期间有效；函数中的错误会返回给渲染调用方。

## HTTP 使用

```go
engine := ego.New()
if err := engine.Parse("home", "<h1><%= title %></h1>"); err != nil {
    return err
}

http.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
    data := map[string]any{"title": "Hello"}
    html, err := engine.RenderString("home", data) // 先渲染，避免模板错误时输出半页
    if err != nil {
        http.Error(w, "template rendering failed", http.StatusInternalServerError)
        return
    }
    w.Header().Set("Content-Type", "text/html; charset=utf-8")
    _, _ = io.WriteString(w, html)
})
```

## API 速查

| API | 用途 |
| --- | --- |
| `New(maps ...FuncMap) *Engine` | 创建引擎并注册函数 |
| `(*Engine).Parse(name, source string) error` | 编译字符串模板；同名模板会被替换 |
| `(*Engine).ParseFS(fsys fs.FS, patterns ...string) error` | 编译文件系统中匹配的模板 |
| `(*Engine).Render(w io.Writer, name string, data any) error` | 缓冲渲染并写入 |
| `(*Engine).RenderTo(w io.Writer, name string, data any) error` | 直接渲染到 writer |
| `(*Engine).RenderString(name string, data any) (string, error)` | 返回渲染结果 |
| `(*Engine).Disassemble(name string) (string, error)` | 查看模板字节码 |
| `Native`、`Native0`～`Native3`、`Native0E`～`Native3E` | 包装原生函数 |
| `ValueOf`、`IntValue`、`FloatValue` 等 | 构造 `NativeFunc` 使用的 `Value` |

模板编译完成后，同一个引擎可并发渲染；渲染期间不要调用 `Parse`、`ParseFS` 或修改共享数据。

`ego` 使用 EJS 风格语法，但不是完整 JavaScript 实现；模板应为可信的应用代码。`<%=` 只转义普通 HTML 字符，不提供 `html/template` 的 URL、JavaScript、CSS 等上下文感知转义。完整语法与类型说明见 [USAGE.md](USAGE.md)。
