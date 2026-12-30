# EJSVM 使用文档

本文以共享 VM 调用帧、字段访问特化、融合字节码和 Native 函数版为基础，并包含最新 bindCall 调整后的直接 NativeFunc 注册方式。项目简介、安装和 Benchmark 数据见 [README.md](README.md)。若使用之前下载的源码，请先查看[旧版源码升级](#旧版源码升级)。本次仅更新文档，未修改引擎文件。示例使用原源码 package ego；若你的包名或导入别名为 ego，请对应替换。

## 目录

- [1. 引擎与渲染 API](#1-引擎与渲染-api)
- [2. 模板标签与表达式](#2-模板标签与表达式)
- [3. 数据访问](#3-数据访问)
- [4. 条件、局部变量和循环](#4-条件局部变量和循环)
- [5. Go 函数注册](#5-go-函数注册)
- [6. 子模板](#6-子模板)
- [7. 文件系统和 Web 集成](#7-文件系统和-web-集成)
- [8. 性能与字节码](#8-性能与字节码)
- [9. 错误、并发和安全](#9-错误并发和安全)
- [10. 完整 API 速查](#10-完整-api-速查)

## 1. 引擎与渲染 API

### 创建和编译

```go
engine := ego.New()

if err := engine.Parse("index.ego", "<h1><%= title %></h1>"); err != nil {
    return err
}
```

`Parse` 接受模板名称和模板源码，编译后保存于 Engine。名称是一个区分大小写的键，不要求特定扩展名。重复 Parse 同名模板会替换该模板，并重新链接专用子模板调用；已有渲染必须先结束。

编译期检查标签结构、表达式语法、已注册的函数及固定参数或普通 Go 可变参数函数的参数数量。直接注册的 NativeFunc 不限制调用参数数量，由回调在执行时进行必要的校验。模板数据类型、字段是否存在、运行时参数转换和部分 include 目标是否存在，要在渲染时检查。

### 三种渲染方式

```go
data := map[string]any{"title": "Hello <Go>"}

// 高性能流式输出。
err := engine.RenderTo(os.Stdout, "index.ego", data)

// 先渲染到内部缓冲区，成功后写入 Writer。
err = engine.Render(os.Stdout, "index.ego", data)

// 返回完整字符串。
html, err := engine.RenderString("index.ego", data)
```

| 方法 | 行为 | 出现模板运行错误 | 适合场景 |
|---|---|---|---|
| RenderTo | 直接写入 Writer | 可能已经输出前半部分 | 流式 HTML、大页面、生成静态文件 |
| Render | 缓冲完整页面后写出 | 模板失败时不会提交页面 | 需要避免渲染失败导致半页输出 |
| RenderString | 返回字符串 | 返回空字符串与错误 | HTML 邮件、离线处理、片段渲染 |

注意：Render 的缓冲只保证模板执行阶段失败不会写出页面，最终 Writer 发生短写或 I/O 错误时仍可能已经写入部分内容。静态模板可直接返回预编译字符串。

以上示例输出的标题内容是 `Hello &lt;Go&gt;`。

## 2. 模板标签与表达式

### 标签

```html
普通文本与 HTML

<%= name %>
<%- trustedHTML %>
<%# 不会出现在输出中的注释 %>
<%%= name %>
```

- 普通文本按原样输出，不需要放在标签中。
- `<%= ... %>` 对 HTML 字符进行转义，包括 `&`、`<`、`>`、单引号和双引号。
- `<%- ... %>` 是原样输出，不进行 HTML 转义。
- `<% ... %>` 用于支持的控制语句和局部变量声明，不能运行任意 Go 或 JS 语句。
- `<%%` 输出字面量 `<%`。例如 `<%%= name %>` 输出 `<%= name %>`。
- 不支持 EJS 的 trim 控制标签（如 `<%_`、`-%>`、`_%>`）；模板中的空格和换行通常会保留。

### 字面量和运算符

```html
<%= "Hello" %>
<%= 'Hello' %>
<%= 42 %>
<%= 3.14 %>
<%= true %>
<%= false %>
<%= null %>

<%= (price + 2) * count %>
<%= score >= 60 && enabled %>
<%= !disabled %>
<%= title + " - " + name %>
```

支持：

| 类别 | 运算符 |
|---|---|
| 算术 | `+` `-` `*` `/` `%` |
| 比较 | `==` `!=` `<` `<=` `>` `>=` |
| 逻辑 | `&&` `\|\|` `!` |
| 一元 | `+` `-` `!` |
| 访问 | `obj.Field` `obj["key"]` `list[0]` |
| 调用 | `fn(a, b)`、`outer(inner(a))` |

**与 JavaScript 的区别：**

- 整数字面量解析为 int64，小数解析为 float64；数值运算和数值比较通常转换为 float64，大整数精度可能因此丢失。如需精确 ID 或金额计算，应保留 Go 类型并使用专用 Go 函数。
- `===`、`!==` 会分别归一为 `==`、`!=`，不提供 JavaScript 的严格相等语义。
- 非数值相等比较使用 Go 的值语义（复杂对象通常使用 reflect.DeepEqual），不是 JS 对象引用比较。
- `&&` 和 `||` 会短路，但结果是布尔值，不是其中一个操作数。
- `nil`、`null`、`undefined` 作为字面量时均表示 nil；普通未知变量仍是错误。
- nil、false、空字符串、零和 NaN 为假；非 nil 的空 map/slice 为真。
- `+` 在任一操作数为普通 string 时可进行字符串拼接。
- 不支持 JS 三元运算符、空值合并、可选链、对象和数组字面量、模板字符串插值等。反引号仅作为 Go 原始字符串字面量使用。
- 运算优先级来自 Go 表达式解析器；建议对复杂混合表达式显式加括号。

## 3. 数据访问

### Map

```go
data := map[string]any{
    "title": "文章列表",
    "site": map[string]any{
        "name": "My Blog",
    },
    "tags": []string{"Go", "Web"},
}
```

```html
<h1><%= title %></h1>
<%= site.name %>
<%= site["name"] %>
<%= tags[0] %>
<%= tags.length %>
```

支持字符串键 map 的点号访问；方括号访问 map 时可对键进行支持的 Go 类型转换。缺少的键、属性或数组越界会产生渲染错误，不会静默忽略。

### 结构体和指针

```go
type User struct {
    Name  string
    Score int
}

type Page struct {
    Title string
    User  *User
}

data := Page{
    Title: "用户详情",
    User:  &User{Name: "Alice", Score: 90},
}
```

```html
<h1><%= Title %></h1>
<p><%= User.Name %>: <%= User.Score %></p>
```

- 根结构体字段直接通过名称访问，不需要 Go 模板的前导点。
- 字段名区分大小写，只能访问可导出的字段（包含可访问的嵌入字段）。
- 不根据 JSON tag 重命名结构体字段；不支持对象方法调用。
- 指针和 interface 会在字段访问时解引用；nil 指针的成员访问失败。
- 不常见的 Go 类型和自定义 Stringer 可以回退到 Go 常规格式化。

### 内置函数和长度

```html
<%= len(users) %>
<%= users.length %>
<%= str(1234) %>
```

- `len` 支持数组、切片、map、string。
- `.length` 同样支持这些类型；map 中实际存在的 `length` 键优先。
- string 的长度和方括号索引以字节为单位，并非 Unicode 字符。
- `str(value)` 将数据转换成字符串；nil 转为空字符串。不等同于 JSON 序列化。

如需 JSON、日期格式化或 Unicode 字符数，应通过 FuncMap 注册 Go 函数。

## 4. 条件、局部变量和循环

### 条件语句

```html
<% if (score >= 90) { %>
    优秀
<% } else if (score >= 60) { %>
    及格
<% } else { %>
    未及格
<% } %>
```

条件需要括号，分支需要花括号。每个标签仅容纳当前支持的一条语句。结束括号 `}` 应放在独立模板标签中（或与 else 写成上述形式）。

### 局部变量

```html
<% let subtotal = price * quantity %>
<% const total = subtotal + shipping %>
<p><%= total %></p>
```

`let`、`const` 和 `var` 都可用于声明带初值的局部变量，三者在本引擎中没有 JS 的完整语义差异。局部变量遮蔽同名根数据，分支及循环体具有独立的编译时作用域，可对内部变量同名遮蔽。

不支持 `total = 10`、`total++`、`total += 1` 等重新赋值，因此不应依赖 JS 的 var/const 规则。

### 循环

```html
<% for (const user of users) { %>
    <p><%= loop.index + 1 %>. <%= user.Name %></p>
<% } %>
```

支持数组和切片（以及可解引用到它们的指针/interface），并可使用 let/var 作为声明关键字。map、字符串、传统 for 和 while 不支持直接遍历；需要时在 Go 中预先转换成切片。

| 循环变量 | 类型 | 含义 |
|---|---|---|
| loop.index | int | 当前下标，从 0 开始 |
| loop.length | int | 当前集合长度 |
| loop.first | bool | 是否是第一项 |
| loop.last | bool | 是否是最后一项 |

`loop` 是循环元数据的保留名称，不可用作 for 循环项变量。

### 嵌套循环

```html
<% for (const group of groups) { %>
    <% let outer = loop %>
    <% for (const user of group.Users) { %>
        <p><%= outer.index %>.<%= loop.index %> <%= user.Name %></p>
    <% } %>
<% } %>
```

保存外层 loop 到局部变量可以在内层循环访问外层下标。空切片不会进入循环体，如需空状态可用 `if (len(users) == 0)`。

## 5. Go 函数注册

### 普通函数（保持现有 Go 工作流）

```go
engine := ego.New(ego.FuncMap{
    "upper": strings.ToUpper,
    "trim":  strings.TrimSpace,

    "money": func(price float64, digits int) string {
        return fmt.Sprintf("%.*f", digits, price)
    },

    "join": func(parts ...string) string {
        return strings.Join(parts, ", ")
    },

    "divide": func(a, b int) (int, error) {
        if b == 0 {
            return 0, errors.New("division by zero")
        }
        return a / b, nil
    },
})
```

```html
<%= upper(trim(title)) %>
<%= money(price, 2) %>
<%= join("Go", "VM", "EJS") %>
<%= divide(12, 3) %>
```

普通函数支持 `func(...) R` 和 `func(...) (R, error)`，包括 Go 可变参数函数（模板中逐个传入参数，不支持 spread）。函数名称必须是合法的表达式标识符，`include` 为保留调用；可以通过注册覆盖内置 len、str。

多个 FuncMap 可按顺序传入 New，后面的同名项覆盖前面的。不需要、也没有公开的 Engine.Funcs 动态注册方法；函数应在创建引擎时提供。

普通函数与泛型适配器调用时会检查参数是否可赋值或可执行受控类型转换。直接 NativeFunc / Native(n, fn) 的 Value 读取和参数类型校验由回调自行处理。例如 2（int64 字面量）可以转换成 int；非整数小数转 int、越界整数转窄类型会报错。不会将普通数字字符串自动解析为数值，也不会自动将任意值格式化为 string 后传给字符串参数。需要时在 Go 函数内显式转换。

常见签名在编译期自动获得 Native 调用计划（例如 `func(string) string`、`func(int,int) int`、`func(float64,int) string`）；不命中时使用普通反射调用。

### 泛型原生适配器（推荐用于常见固定参数函数）

```go
engine := ego.New(ego.FuncMap{
    "baseScore": ego.Native0(func() int {
        return 100
    }),
    "trim": ego.Native1(strings.TrimSpace),
    "add": ego.Native2(func(a, b int) int {
        return a + b
    }),
    "clamp": ego.Native3(func(n, lo, hi int) int {
        if n < lo {
            return lo
        }
        if n > hi {
            return hi
        }
        return n
    }),
    "divide": ego.Native2E(func(a, b int) (int, error) {
        if b == 0 {
            return 0, errors.New("division by zero")
        }
        return a / b, nil
    }),
})
```

```html
<%= baseScore() %>
<%= trim(name) %>
<%= add(1000, 2000) %>
<%= add(clamp(score, 0, 100), 10) %>
<%= divide(12, 3) %>
```

| 包装器 | 目标函数 |
|---|---|
| Native0 | func() R |
| Native1 | func(A) R |
| Native2 | func(A, B) R |
| Native3 | func(A, B, C) R |
| Native0E | func() (R, error) |
| Native1E | func(A) (R, error) |
| Native2E | func(A, B) (R, error) |
| Native3E | func(A, B, C) (R, error) |

调用时不会使用 reflect.Call；普通 string、int、int64、uint64、float64 和 bool 可通过类型化 Value 传递。其他 Go 类型仍可能通过 any 和反射完成转换。函数内部创建字符串、切片或对象仍会产生正常的 Go 内存分配。

### 固定参数 Native 回调

固定参数数量不限于 0～3；需要手动检查类型或超过三个固定参数的函数，可以使用 `Native(arity, fn)`。arity 必须与模板中的实际参数数量一致，由 Parse 阶段校验。

```go
engine := ego.New(ego.FuncMap{
    "inc": ego.Native(1, func(args []ego.Value) (ego.Value, error) {
        n, ok := args[0].Int64()
        if !ok {
            return ego.Value{}, fmt.Errorf("inc: integer required")
        }
        if n == (1<<63)-1 {
            return ego.Value{}, fmt.Errorf("inc: integer overflow")
        }
        return ego.Int64Value(n + 1), nil
    }),
})
```

```html
<%= inc(1000) %>
```

`NativeFunc` 的类型为：

```go
type NativeFunc func([]Value) (Value, error)
```

### 直接注册 NativeFunc（可变参数）

应用新版 bindCall 后，FuncMap 可以直接注册 `NativeFunc` 或与其签名完全相同的匿名函数 `func([]Value) (Value, error)`。不必再包装为 `Native(n, fn)`，也不需要额外的 NativeVariadic 接口。

两种写法都有效：

```go
engine := ego.New(ego.FuncMap{
    // 无数量限制：可以传入零个或多个参数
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

    // 显式 NativeFunc 类型，函数自己的最少参数约束
    "max": ego.NativeFunc(func(args []ego.Value) (ego.Value, error) {
        if len(args) == 0 {
            return ego.Value{}, fmt.Errorf("max: requires at least one argument")
        }

        result, ok := args[0].Float64()
        if !ok {
            return ego.Value{}, fmt.Errorf("max: expected number")
        }

        for _, arg := range args[1:] {
            n, ok := arg.Float64()
            if !ok {
                return ego.Value{}, fmt.Errorf("max: expected number")
            }
            if n > result {
                result = n
            }
        }

        return ego.FloatValue(result), nil
    }),
})
```

```html
<%= sum() %>              <%# 0 %>
<%= sum(10) %>            <%# 10 %>
<%= sum(1, 2, 3, 4) %>    <%# 10 %>
<%= max(5, 12, 3) %>      <%# 12 %>
```

`max()` 可以通过编译，但在渲染时返回回调定义的错误。需要强制编译期检查参数个数时，请使用 `Native(n, fn)` 或泛型适配器，而不是直接注册。

#### 固定前缀 + 可变参数

例如 `join(sep, parts...)`，至少需要分隔符参数：

```go
"join": func(args []ego.Value) (ego.Value, error) {
    if len(args) < 1 {
        return ego.Value{}, fmt.Errorf("join: separator required")
    }

    sep, ok := args[0].AsString()
    if !ok {
        return ego.Value{}, fmt.Errorf("join: expected string separator")
    }

    var b strings.Builder
    for i, arg := range args[1:] {
        part, ok := arg.AsString()
        if !ok {
            return ego.Value{}, fmt.Errorf("join: expected string argument %d", i+2)
        }
        if i > 0 {
            b.WriteString(sep)
        }
        b.WriteString(part)
    }

    return ego.StringValue(b.String()), nil
},
```

```html
<%= join(",") %>                           <%# 空字符串 %>
<%= join("-", "a", "b", "c") %>            <%# a-b-c %>
```

这仍然是模板侧逐个传参，不支持 `fn(items...)`、`fn(...items)` 或 JS spread 语法。切片可以作为一个普通参数接收，但不会自动展开。字符串拼接和生成输出字符串自身仍可能分配内存。

#### 注册方式对比

| 方式 | 参数数量 | 参数类型处理 | 反射调用 |
|---|---|---|---|
| 普通 Go 固定参数函数 | 编译时根据签名校验 | 自动 | 常见签名无；其余有 |
| 普通 Go 可变参数函数 | 编译时校验最少固定参数 | 自动 | 有 |
| 直接 NativeFunc / 同签名函数 | 任意；回调运行时自行检查 | 手动读取 Value | 无 |
| Native(n, fn) | 编译时固定 n 个 | 手动读取 Value | 无 |
| Native0～Native3 及 E 变体 | 编译时固定数量 | 泛型自动适配 | 无 reflect.Call；少见类型转换可能用反射 |

#### 性能与副作用

直接 NativeFunc 与 Native(n, fn) 使用相同的 callPlan.native 和 CALL_NATIVE / CALL_NATIVE_WRITE 指令。在编译时完成函数签名识别；渲染时直接从操作数栈借用实际参数切片，无须为了可变参数额外构造 []any、[]reflect.Value 或新切片。

它省去泛型自动转换层，但仍需回调自行进行参数检查，实际耗时取决于具体实现。这项增量调整尚未单独运行 Benchmark，不能将既有实测数据直接视为新注册方式的实测结果。

原生回调并不自动等于纯函数。若循环或子模板中实际调用了 Go helper（包括直接 NativeFunc），编译器可能为保护原有快照语义而关闭相应借用优化。仅注册而未调用的函数不会影响其他模板的快速执行路径。

#### 旧版源码升级

如果 `bindCall` 目前只识别 `nativeBinding`，请将原有函数开头的 nativeBinding 分支扩展为下列 switch；后面的 autoNative、返回值校验、反射参数绑定与执行代码保留不变。

```go
switch f := fn.(type) {
case NativeFunc:
    if f == nil {
        return callPlan{}, fmt.Errorf("%s: nil native function", name)
    }
    return callPlan{name: name, native: f}, nil

case func([]Value) (Value, error):
    if f == nil {
        return callPlan{}, fmt.Errorf("%s: nil native function", name)
    }
    return callPlan{name: name, native: NativeFunc(f)}, nil

case nativeBinding:
    if f.fn == nil {
        return callPlan{}, fmt.Errorf("%s: nil native function", name)
    }
    if f.arity != argc {
        return callPlan{}, fmt.Errorf("%s: expected %d arguments, got %d", name, f.arity, argc)
    }
    return callPlan{name: name, native: f.fn}, nil
}
```

此片段位于引擎包内部的 `bindCall(name string, fn any, argc int)` 函数中，不是业务代码。不要在旧 nativeBinding 分支之外重复添加它。无需修改 callPlan、NativeFunc 定义、操作码、VM 或模板语法。

### Value 参数与返回值

参数 slice 由 VM 借用提供，仅在当前调用期间有效；不要修改或保留底层 slice，不要将其交给异步任务。可复制单个 Value，但其引用的 Go 对象仍由调用方管理。

Value 公开方法：

| 读取 | 构造 |
|---|---|
| `Int64() (int64, bool)` | `IntValue(int)` / `Int64Value(int64)` |
| `Uint64() (uint64, bool)` | `Uint64Value(uint64)` |
| `Float64() (float64, bool)` | `FloatValue(float64)` |
| `AsString() (string, bool)` | `StringValue(string)` |
| `Bool() (bool, bool)` | `BoolValue(bool)` |
| `Interface() any` | `ValueOf(any)` |

bool 返回值指示该类型读取或转换是否成功。整数读取只接受适用的基础数值类型和范围，浮点读取可处理更多 Go 数值类型，字符串和 bool 读取检查对应基础类型。Value 零值代表 nil。

### 函数错误处理

函数返回非 nil error 时，渲染失败。引擎也会捕获函数调用阶段的 panic 并返回模板错误，但这不意味着任何 Writer 或自定义数据上的 panic 都被统一捕获。自定义函数必须自行确保并发安全，避免在渲染中修改共享数据。

## 6. 子模板

### 继承当前作用域

```go
if err := engine.Parse("header.ego", "<h1><%= title %></h1>"); err != nil {
    return err
}
if err := engine.Parse("index.ego", `<%- include("header.ego") %>`); err != nil {
    return err
}
```

```go
out, err := engine.RenderString("index.ego", map[string]any{
    "title": "Hello",
})
```

输出：

```html
<h1>Hello</h1>
```

无第二个参数的 include 可以访问父模板当前可见的局部变量及根数据。子模板内部新声明的变量不会覆盖父模板的局部变量。

### 显式数据作用域

```go
type User struct {
    Name  string
    Score int
}

if err := engine.Parse("row.ego", `<li><%= Name %>: <%= Score %></li>`); err != nil {
    return err
}
if err := engine.Parse("index.ego", `<ul><% for (const user of users) { %><%- include("row.ego", user) %><% } %></ul>`); err != nil {
    return err
}
```

```go
data := map[string]any{
    "users": []User{
        {Name: "Alice", Score: 95},
        {Name: "Bob", Score: 90},
    },
}
html, err := engine.RenderString("index.ego", data)
```

输出：

```html
<ul><li>Alice: 95</li><li>Bob: 90</li></ul>
```

显式传入的数据成为子模板自己的根数据，不再继承父模板变量；`include("part", nil)` 也表示显式 nil，而非继承当前作用域。

### include 的输出模式

| 模板写法 | 行为 |
|---|---|
| `<%- include("row.ego") %>` | 直接输出到当前 Writer |
| `<%- include("row.ego", user) %>` | 直接输出；满足条件时可借用局部字段 |
| `<%= include("row.ego", user) %>` | 先渲染子模板字符串，再对整个片段转义 |
| `<% let fragment = include("row.ego", user) %>` | 取得子模板字符串 |
| `<%- include(partName, user) %>` | 支持动态模板名称；走普通 include 路径 |

子模板本身的未转义 HTML 标签通常使用 raw include 插入，但子模板内部来自数据的 HTML 文本应继续使用 `<%= ... %>`。

名称必须与 Parse 或 ParseFS 注册的名称完全一致。不会自动补充扩展名，也不会按照调用模板目录解析相对路径，不会在渲染时从磁盘查找未知模板。前向引用可以编译，但应确保所有使用到的子模板在渲染前完成注册。递归 include 最大嵌套深度为 32（根模板深度为 0），超过限制会返回错误。

### 循环子模板快速路径

```html
<% for (const user of users) { %><%- include("row.ego", user) %><% } %>
```

编译器可以生成 `INCLUDE_LOCAL_WRITE`；如果循环体只有这条 include，且参数为当前循环项，可进一步生成 `FOR_INCLUDE_LOCAL_WRITE`。循环体的额外空白文本也属于输出，可能使超级指令融合条件不再满足，但一般 direct include 仍可使用。

满足借用安全分析条件时，循环元素以 reflect.Value 传入，不需要逐个结构体进行 any 装箱。包含无法确认安全的 Go helper、普通/动态 include、缺失或循环依赖等情况会采用保守的值快照路径。模板数据应在渲染期间保持只读，这也是启用此类优化的前提。

## 7. 文件系统和 Web 集成

### 从目录加载

假设项目结构如下：

```text
demo/
├── main.go
├── ego/
└── templates/
    ├── index.ego
    └── partials/
        └── row.ego
```

```go
engine := ego.New()

if err := engine.ParseFS(
    os.DirFS("templates"),
    "*.ego",
    "partials/*.ego",
); err != nil {
    return err
}
```

模板名称分别是 `index.ego`、`partials/row.ego`。因此 index 中引用：
 
```html
<%- include("partials/row.ego", user) %>
```

ParseFS 使用 Go 标准库 fs.Glob。需要列出对应匹配模式，不要依赖 `**` 自动递归扫描；任一 pattern 未匹配文件时返回错误。加载中途失败可能已注册之前成功的模板，因此建议启动失败时重新创建 Engine，或直接退出。

### embed.FS + net/http（完整示例）

沿用上面的目录结构，把以下代码保存为 main.go。模块路径根据自己的 go.mod 修改。

```go
package main

import (
    "embed"
    "io"
    "io/fs"
    "log"
    "net/http"

    "example.com/demo/ego"
)

//go:embed templates
var files embed.FS

type User struct {
    Name  string
    Score int
}

func main() {
    engine := ego.New()

    templates, err := fs.Sub(files, "templates")
    if err != nil {
        log.Fatal(err)
    }

    if err := engine.ParseFS(templates, "*.ego", "partials/*.ego"); err != nil {
        log.Fatal(err)
    }

    mux := http.NewServeMux()

    mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        data := map[string]any{
            "title": "用户列表",
            "users": []User{
                {Name: "Alice", Score: 90},
                {Name: "Bob", Score: 85},
            },
        }

        // 渲染成功后才写状态和响应体，避免模板错误产生半页。
        body, err := engine.RenderString("index.ego", data)
        if err != nil {
            log.Printf("render index: %v", err)
            http.Error(w, "Internal Server Error", http.StatusInternalServerError)
            return
        }

        w.Header().Set("Content-Type", "text/html; charset=utf-8")
        if _, err := io.WriteString(w, body); err != nil {
            log.Printf("write response: %v", err)
        }
    })

    log.Fatal(http.ListenAndServe(":8080", mux))
}
```

templates/index.ego：

```html
<!doctype html>
<html lang="zh-CN">
<head>
    <meta charset="utf-8">
    <title><%= title %></title>
</head>
<body>
    <h1><%= title %></h1>
    <% if (len(users) == 0) { %>
        <p>暂无用户</p>
    <% } else { %>
        <ul><% for (const user of users) { %><%- include("partials/row.ego", user) %><% } %></ul>
    <% } %>
</body>
</html>
```

templates/partials/row.ego：

```html
<li><%= Name %>：<%= Score %></li>
```

如需大页面直接输出，可以用 RenderTo：

```go
w.Header().Set("Content-Type", "text/html; charset=utf-8")
if err := engine.RenderTo(w, "index.ego", data); err != nil {
    log.Printf("stream failed: %v", err)
    // 响应可能已经开始发送；不要再无条件调用 http.Error。
}
```

RenderTo 不保证实时网络刷新；实际缓冲、连接断开和取消行为取决于 Writer、HTTP 服务器及中间件，模板引擎没有专门的 context.Context 渲染接口。

## 8. 性能与字节码

### 查看编译出的指令

```go
listing, err := engine.Disassemble("index.ego")
if err != nil {
    return err
}
fmt.Println(listing)
```

输出包含局部槽位数量、常量数量、字节码指令、操作数和源码行号。具体索引依模板内容而变，不是稳定的外部 ABI。

| 指令 | 说明 |
|---|---|
| WRITE_LOCAL / WRITE_GLOBAL | 变量直接输出 |
| WRITE_MEMBER / WRITE_GLOBAL_MEMBER | 单层字段输出与字段索引特化 |
| LOAD_LOCAL_FIELD / LOAD_GLOBAL_FIELD | 表达式中的字段直接加载 |
| JFALSE_LOCAL / JFALSE_GLOBAL | 变量读取和条件跳转融合 |
| CALL / CALL_NATIVE | 普通或原生函数调用（包含直接 NativeFunc） |
| CALL_NATIVE_WRITE | 原生函数调用后直接输出 |
| INCLUDE_WRITE | 子模板流式输出 |
| INCLUDE_LOCAL_WRITE | 预链接的局部变量子模板调用 |
| FOR_INCLUDE_LOCAL_WRITE | 单 include 循环的融合路径 |

典型零分配路径：

- 静态模板，跳过 VM 上下文。
- 流式输出普通字符串、基础数值和 HTML 字符转义。
- 结构体字段循环（预热字段缓存、只读数据）。
- 安全借用的循环子模板，父子模板共用一个 VM 实例。
- 基础类型原生函数操作（函数自身不分配）。

实际是否零分配与数据类型、Writer（是否实现 io.StringWriter 等）、sync.Pool 命中情况、执行表达式、缓存预热和 Go 版本有关。RenderString / Render 的动态输出需要缓冲，不能期待所有场景都为 0。

### 性能测试与诊断

```bash
go test ./ego -v -run 'Test.*ZeroAllocation'
go test ./ego -run '^$' -bench '^BenchmarkTemplates$' -benchmem -cpu=1 -count=5

# 重点对比 IncludeLoop、IncludeLoop1000
go test ./ego -run '^$' -bench '^BenchmarkTemplates$/^IncludeLoop.*$' -benchmem -cpu=1 -count=5

# 原生与反射调用
go test ./ego -run '^$' -bench '^BenchmarkNativeFunctions$' -benchmem -cpu=1 -count=5

# CPU / 内存分析
go test ./ego -run '^$' -bench '^BenchmarkTemplates$/^IncludeLoop1000$/^Stream$/^EJSVM$' -cpuprofile cpu.pprof -memprofile mem.pprof
go tool pprof -top cpu.pprof
go tool pprof -top -alloc_space mem.pprof
```

建议使用相同机器、Go 版本、输入数据和输出模式多次运行，避免将流式渲染与缓冲渲染混在一起比较。BenchmarkTemplates 会先验证对应 EJSVM、HTMLTemplate、TextTemplate 的输出与测试用例一致，但它不是对全部模板语法、上下文安全能力或数据类型的等价性证明。

## 9. 错误、并发和安全

### 常见错误

| 现象 | 原因 / 处理 |
|---|---|
| unknown template | 未注册模板、名称或文件路径不一致 |
| undefined variable | 变量不存在或显式子模板作用域隔离了父级数据 |
| unknown property | 字段名不正确、字段不可访问或 nil 指针 |
| missing map key / index out of bounds | map 缺少键或索引越界 |
| wrong argument count / unknown function | 编译时函数未注册或固定 / 普通 Go 可变参数函数的参数数量不符；直接 NativeFunc 的实参数量由回调运行时决定 |
| cannot convert | 运行时传入的类型或数值范围不符合 Go 函数要求 |
| unsupported statement / expression | 使用了未支持的语言能力 |
| for...of requires array or slice | 数据不是数组或切片 |
| maximum include depth exceeded | 子模板递归过深 |
| io.ErrShortWrite | Writer 返回的写入字节数不足 |

编译和运行错误通常带模板名、行号（嵌套 include 还可带调用链）。使用 errors.Is 可识别通过 %w 包装的特定错误，例如自定义函数返回的 error 和 io.ErrShortWrite。不要把完整错误细节直接展示给外部访客。

### 并发与热更新

- Engine 并发渲染：支持，前提是所有 Parse 已完成。
- Parse / ParseFS 与 Render 并发：不支持。
- 数据及函数：并发期间应只读或由调用方保证同步，不能修改被借用的切片或结构体；不要并发复用不安全的同一个 Writer。
- 如需热更新，构建新的 Engine，成功 ParseFS 后使用 atomic.Pointer[ego.Engine] 或 RWMutex 替换旧 Engine 的引用。已开始的请求继续使用旧实例。
- 不要复制已经使用过的 Engine 值；以 *Engine 传递。

### HTML 安全边界

EJSVM 不是不可信模板沙箱。只允许开发者控制模板源码和已注册函数。用户输入应作为 data 传入而不是拼接进入模板源码。

```html
<!-- 推荐：用户输入作为普通 HTML 文本 -->
<p><%= userInput %></p>

<!-- 危险：不要直接输出不可信 HTML -->
<p><%- userInput %></p>
```

`<%= ... %>` 只做 HTML 字符转义，不验证 URL scheme，不理解引号外的 HTML 属性、JavaScript、CSS 或脚本模板字符串。例如字符串含有 `javascript:` 时，单靠 HTML 字符转义不能保证 href 安全；不要将不可信数据插入这些上下文。应在业务层使用适当的校验、编码和安全构造方法，或针对复杂动态 HTML 使用具有上下文感知逃逸能力的 html/template。

Include 只能执行已经注册的模板，仍建议对来自用户的动态模板名称限制允许范围，避免访问不该输出的模板片段。高成本模板、递归、巨型数据和自定义函数仍可能消耗 CPU 或内存；引擎没有通用运行时间或输出大小限制。

## 10. 完整 API 速查

```go
type FuncMap map[string]any

func New(maps ...FuncMap) *Engine

func (e *Engine) Parse(name, source string) error
func (e *Engine) ParseFS(fsys fs.FS, patterns ...string) error
func (e *Engine) RenderTo(w io.Writer, name string, data any) error
func (e *Engine) Render(w io.Writer, name string, data any) error
func (e *Engine) RenderString(name string, data any) (string, error)
func (e *Engine) Disassemble(name string) (string, error)

// NativeFunc 可直接作为 FuncMap 值注册（新版 bindCall，任意实参数量）。
type NativeFunc func([]Value) (Value, error)

// Native 包装固定参数数量的原生函数，编译期校验 arity。
func Native(arity int, fn NativeFunc) any

func Native0[R any](fn func() R) any
func Native1[A, R any](fn func(A) R) any
func Native2[A, B, R any](fn func(A, B) R) any
func Native3[A, B, C, R any](fn func(A, B, C) R) any

func Native0E[R any](fn func() (R, error)) any
func Native1E[A, R any](fn func(A) (R, error)) any
func Native2E[A, B, R any](fn func(A, B) (R, error)) any
func Native3E[A, B, C, R any](fn func(A, B, C) (R, error)) any

func ValueOf(v any) Value
func IntValue(v int) Value
func Int64Value(v int64) Value
func Uint64Value(v uint64) Value
func FloatValue(v float64) Value
func BoolValue(v bool) Value
func StringValue(v string) Value

func (v Value) Interface() any
func (v Value) Int64() (int64, bool)
func (v Value) Uint64() (uint64, bool)
func (v Value) Float64() (float64, bool)
func (v Value) AsString() (string, bool)
func (v Value) Bool() (bool, bool)
```

以上为接口声明速查，不是需要再次复制进源码的实现。使用示例中的短代码片段也假定已导入对应的标准库与项目中的 ego 包，并处于返回 error 的函数或其他合适的上下文中。
