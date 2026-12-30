# EJSVM

纯 Go 实现的 EJS 风格 Web 模板引擎，使用预编译字节码与栈式虚拟机执行模板。保留熟悉的 `<% ... %>`、`<%= ... %>`、`<%- ... %>` 语法，不依赖 Node.js、JavaScript 运行时、Go 标准库模板引擎或第三方库。

**Go 1.21+ · 标准库实现 · 无 unsafe · 支持流式渲染**

完整语法、函数注册、嵌入文件系统、HTTP 集成、错误处理及 API 参考见 [使用文档](USAGE.md)。

## 特性

- 编译与执行分离：一次 Parse，重复渲染。
- 表达式、条件、局部变量、嵌套循环、子模板与 Go 自定义函数。
- 支持 `map`、结构体、指针、数组和切片作为数据。
- `FuncMap` 兼容普通 Go 函数、Go 可变参数函数、泛型 Native 适配器及直接注册的 `NativeFunc`（需应用新版 bindCall）。
- `RenderTo` 直接写入 `io.Writer`；`Render` 和 `RenderString` 提供缓冲渲染。
- 静态模板快速路径、类型化操作数栈、共享 VM 调用帧、原子字段缓存及融合字节码。
- 已在用户提供的 Benchmark 中观察到常见流式渲染与纯数值函数调用的 0 allocs/op（并非所有数据、函数、Writer 都能零分配）。

> 这是 EJS **风格的模板语言子集**，不是完整 JavaScript 实现。模板必须是可信的应用程序代码。HTML 转义仅为普通 HTML 字符转义，而非 `html/template` 的上下文感知安全机制。

## 安装

当前为可直接复制的单文件 Go 包，并非已经公布的远程 Go module。

在自己的 Go 项目中创建 `ego/` 目录，把 [ego_vm.go](ego_vm.go) 放进去，并将 [ego_vm_test.go](ego_vm_test.go) 放在同一目录（可选，用于测试）。

示例目录：

```text
demo/
├── go.mod
├── main.go
└── ego/
    ├── ego_vm.go
    └── ego_vm_test.go
```

如果还没有初始化模块，在项目根目录执行：

```bash
go mod init github.com/opentoys/pkg/encoding/ego
```

以下示例的导入路径 `github.com/opentoys/pkg/encoding/ego` 对应上述模块；实际项目使用自己的 module 路径。如果本地包名或导入别名为 `ego`，将示例中的 `ego` 替换为 `ego` 即可。旧版模板引擎文件若同样声明 `package ego`，不要与当前版本重复放在同一个包内。

> 版本说明：本文新增的直接 NativeFunc 注册方式基于最新讨论的 bindCall 修改。如果仍使用此前下载的源码，请先按 [使用文档中的升级说明](USAGE.md#旧版源码升级) 更新 bindCall；本次文档更新不修改引擎源码。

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
        "upper": strings.ToUpper,
        "add": ego.Native2(func(a, b int) int {
            return a + b
        }),
    })

    if err := engine.Parse("index", `
<h1><%= upper(title) %></h1>
<% if (show) { %>
<ul>
<% for (const user of users) { %>
    <li><%= loop.index + 1 %>. <%= user.Name %></li>
<% } %>
</ul>
<% } %>
<p>Total: <%= add(10, 20) %></p>
`); err != nil {
        log.Fatal(err)
    }

    type User struct{ Name string }

    data := map[string]any{
        "title": "EJSVM",
        "show":  true,
        "users": []User{{Name: "Alice"}, {Name: "Bob"}},
    }

    if err := engine.RenderTo(os.Stdout, "index", data); err != nil {
        log.Fatal(err)
    }
}
```

```bash
go run .
```

## 自定义函数

FuncMap 可以同时注册普通函数、Go 可变参数函数、固定参数 Native、泛型 Native 和直接 NativeFunc。

```go
engine := ego.New(ego.FuncMap{
    // 普通 Go 函数：常见签名自动走原生调用路径
    "upper": strings.ToUpper,

    // 普通 Go 可变参数函数
    "join": func(parts ...string) string {
        return strings.Join(parts, ",")
    },

    // 泛型适配器：固定参数，自动转换类型
    "add": ego.Native2(func(a, b int) int {
        return a + b
    }),

    // 直接原生函数：任意数量参数（新版 bindCall）
    "sum": func(args []ego.Value) (ego.Value, error) {
        var total float64
        for _, arg := range args {
            n, ok := arg.Float64()
            if !ok {
                return ego.Value{}, fmt.Errorf("sum: expected number")
            }
            total += n
        }
        return ego.FloatValue(total), nil
    },
})
```

```html
<%= upper("hello") %>
<%= join("Go", "VM", "EJS") %>
<%= add(100, 200) %>
<%= sum() %>
<%= sum(1, 2, 3, 4) %>
```

| 注册方式 | 参数数量 | 调用方式 |
|---|---|---|
| 普通 Go 函数 | 根据函数签名 | 自动原生或反射 |
| Go 可变参数函数 | 最少固定前缀数量 | 反射 |
| NativeFunc / func([]Value) (Value, error) | 不限制；函数内部检查 | 原生调用 |
| Native(n, fn) | 固定 n 个；编译期校验 | 原生调用 |
| Native0～Native3 / Native0E～Native3E | 固定数量；编译期校验 | 原生调用，自动类型转换 |

直接注册 NativeFunc 与 Native(n, fn) 共用同一条原生执行路径，无须额外的 NativeVariadic API。参数 slice 为 VM 临时借用的操作数，不得修改或保留；普通函数仍可与原生函数混合注册，并不会使其他模板失去快速路径。

详细参数校验、Value 类型及性能约定见 [Go 函数注册](USAGE.md#5-go-函数注册)。

## 模板语法一览

| 语法 | 说明 |
|---|---|
| `<%= name %>` | HTML 字符转义后输出 |
| `<%- html %>` | 原样输出（仅用于可信 HTML） |
| `<%# comment %>` | 模板注释 |
| `<%%` | 输出字面量 `<%` |
| `<% let total = price * count %>` | 局部变量声明 |
| `<% if (enabled) { %>...<% } %>` | 条件分支 |
| `<% for (const item of items) { %>...<% } %>` | 遍历数组或切片 |
| `<%= helper(a, b) %>` | 普通或原生 Go 函数调用 |
| `<%- include("header.ego") %>` | 继承作用域的子模板 |
| `<%- include("row.ego", item) %>` | 显式传入数据的子模板 |

## API 概览

| API | 作用 |
|---|---|
| `New(maps ...FuncMap) *Engine` | 创建引擎；注册函数 |
| `Parse(name, source string) error` | 编译字符串模板 |
| `ParseFS(fsys fs.FS, patterns ...string) error` | 读取并编译文件系统中的模板 |
| `RenderTo(w io.Writer, name string, data any) error` | 流式直接输出 |
| `Render(w io.Writer, name string, data any) error` | 完整渲染成功后写入 Writer |
| `RenderString(name string, data any) (string, error)` | 返回渲染字符串 |
| `Disassemble(name string) (string, error)` | 查看字节码和融合指令 |

启动时统一创建、注册函数和编译模板。编译完成后，一个引擎可被多个 goroutine 并发渲染；渲染期间不要调用 Parse，也不要修改共享数据或其引用的内容。

## 性能

架构：

```text
模板源码 → 标签解析 → 表达式 AST → 字节码 / 特化指令 → VM → io.Writer
                                                   ├─ 共享调用帧
                                                   ├─ 类型化 Value 栈
                                                   └─ 字段访问缓存
```

以下为用户提供的当前版本 **单次 Stream Benchmark 样本**，耗时单位均为 ns/op，输出到 `io.Discard`，模板已编译和预热。

| 场景 | EJSVM ns/op | html/template ns/op | text/template ns/op | EJSVM B/op | EJSVM allocs/op |
|---|---:|---:|---:|---:|---:|
| Static | 137.2 | 644.6 | 232.5 | 0 | 0 |
| Variable | 455.6 | 2,803 | 877.1 | 0 | 0 |
| Escape | 1,065 | 6,186 | 6,355 | 0 | 0 |
| NativeAdd | 1,023 | 10,811 | 4,348 | 0 | 0 |
| NativeNested | 1,252 | 10,060 | 6,343 | 0 | 0 |
| Loop100 | 108,220 | 984,575 | 319,429 | 3 | 0 |
| Loop1000 | 1,094,165 | 12,583,358 | 1,744,353 | 36 | 0 |
| Include | 1,196 | 5,629 | 1,959 | 0 | 0 |
| IncludeLoop | 138,838 | 1,166,532 | 386,960 | 5 | 0 |
| IncludeLoop1000 | 1,522,160 | 16,449,005 | 3,828,525 | 166 | 0 |
| Page | 111,283 | 1,013,741 | 333,348 | 25 | 1 |

这些结果来自用户在已实现的共享 VM 版本上提供的运行输出，而非本文件编写时重新执行的测试。尚未单独实测直接 NativeFunc 注册的增量修改；表中的 NativeAdd、NativeNested 样本对应原有原生调用路径。CPU、Go 版本和运行负载会影响结果；`0 allocs/op` 为 Benchmark 的平均整数统计，并不意味着每次渲染都严格零分配。标准库 HTML 模板还具备更强的上下文转义功能，不能将性能数字视为完全等价的安全功能对比。

## 测试

从项目根目录运行（如果把引擎作为单独 module 使用，则可改为 `./...`）：

```bash
go test ./ego
go test -race ./ego

# 稳态渲染：标准库对比、流式与缓冲模式
go test ./ego -run '^$' -bench '^BenchmarkTemplates$' -benchmem -cpu=1 -count=5

# 原生函数适配
go test ./ego -run '^$' -bench '^BenchmarkNativeFunctions$' -benchmem

# 冷启动 / 预编译
go test ./ego -run '^$' -bench '^BenchmarkTemplatesCompile$' -benchmem

# 并发渲染
go test ./ego -run '^$' -bench '^BenchmarkTemplatesParallel$' -benchmem -cpu=1,4,8
```

## 使用限制

- 不执行任意 JavaScript 或 Go 代码；不支持 JS 对象/数组字面量、箭头函数、传统三段式 for、while、赋值更新、管道和模板字符串插值。
- 没有自动转义 HTML 属性上下文、URL、JavaScript 或 CSS 的机制；不应直接用不可信输入构造这些上下文。
- 循环只遍历数组和切片；map 不支持直接 for...of 遍历。
- 不提供模板自动重载或并发 Parse；需要热更新时可在独立 Engine 上重新编译后原子替换。
- 原生函数支持受控的 Go 类型转换；复杂类型与一般函数仍可能使用反射和分配。
- 缓冲渲染和生成新字符串的函数通常需要分配。

更多示例及完整约定见 [USAGE.md](USAGE.md)。
