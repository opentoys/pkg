# docdb

单文件、Schema 定义的内存文档数据库。提交记录和事务暂存保存二进制行，
日志负责持久化；查询、排序、索引和源数据聚合按 Schema 直接读取字段槽位。
只使用 Go 标准库，需要 Go 1.22 或更高版本。

## 创建与查询

`Collection(name)` 只获取句柄。新集合必须先调用 `Create` 或 `AutoSchema`；未创建集合上的数据操作返回错误。
已有数据库重开后直接使用集合句柄，无需再次创建。

Open 对数据库文件申请系统级独占访问，同一文件多次打开会返回错误，Close 或进程退出释放独占。
Compact 在替换数据文件前先独占新文件；符号链接指向同一文件时也受保护，硬链接文件会被拒绝。
单个 DB 实例使用一把读写锁：普通读取可以并发；写入、事务、Compact 和 Close 独占数据库，写入期间其他集合的操作也会等待。
普通操作不提供跨集合快照。
事务句柄仅供单个 goroutine 顺序使用。支持 Windows、macOS、Linux 和 BSD，其他平台 Open 返回错误。

```go
import (
    "context"
    "github.com/opentoys/pkg/encoding/docdb"
)

ctx := context.Background()
db, err := docdb.Open("data.db")
if err != nil { return err }
defer db.Close()

users := db.Collection("users")
err = users.Create(ctx, docdb.Schema{
    Fields: []docdb.Field{
        {Name: "_id", Type: docdb.TypeString, Required: true},
        {Name: "age", Type: docdb.TypeInt},
        {Name: "name", Type: docdb.TypeString, Nullable: true},
    },
    Indexes: []docdb.Index{
        {Field: "age", Type: docdb.IndexSkipTable},
    },
})
if err != nil { return err }

type User struct {
    ID   string  `docdb:"_id"`
    Age  int     `docdb:"age"`
    Name *string `docdb:"name"`
}
name := "Ada"
err = users.Insert(ctx, []any{
    User{ID: "ada", Age: 28, Name: &name},
    docdb.Map{"age": 17}, // 未提供 _id，自动生成时间前缀 ID
})
if err != nil { return err }

// 单条传结构体或 Map；批量直接传切片，例如 []*User，无需 ...。
// 每次批量插入作为一个原子提交，空切片返回错误。

var adults []User
err = users.Filter(docdb.Map{
    "age": docdb.Map{docdb.OpGte: 18},
    docdb.OpSort: []docdb.SortField{{Field: "age", Direction: docdb.OpDesc}},
    docdb.OpLimit: 10,
}).Find(ctx, &adults)
if err != nil { return err }
```

运行完整示例：`go run ./encoding/docdb/cmd`。示例创建临时数据库并在退出时清理。
生产程序应检查 `Close` 的返回错误。

## Schema 与约束

```go
type ChangeOp uint8
const (
    Add ChangeOp = iota // 零值，Create 中只能使用 Add
    Mod
    Del
)
type Schema struct {
    Fields  []Field
    Indexes []Index
}
type Field struct {
    Op       ChangeOp
    Name     string
    Type     FieldType
    Required bool
    Nullable bool
}
type Index struct {
    Op    ChangeOp
    Field string
    Type  string
}
```

集合持久化定义仅包含 `Name`、`Fields`、`Indexes`。Name 来自句柄。
当前字段和索引定义不保存 Op；变更日志保存请求的 Op。
没有 Schema 版本。可以显式管理 Schema，也可以通过结构体增量推断字段：

```go
type User struct {
    ID   string  `docdb:"_id"`
    Name string  `docdb:"name"`
    Note *string `docdb:"note"`
}
err = users.AutoSchema(ctx, User{})
```

`AutoSchema` 接受结构体值或结构体指针（包括类型化 nil 指针），使用与文档读写相同的导出字段、类型和 `docdb` 标签规则。
集合不存在时创建；存在时只添加缺失字段，已有字段和索引不删除、不自动修改；已有字段类型不一致，或结构体字段可为 null 而已有字段不允许 null 时返回错误，整个变更不生效。
普通字段默认可缺失、不可 null；指针和 `[]byte` 字段允许 null；`_id` 始终为必填、不可 null 的 string。未声明 `_id` 时自动补充。
重复调用且无变更不会写日志；此方法不创建用户索引，也不支持事务句柄。

字段和集合名称必须是有效 UTF-8，不能为空或以 `$` 开头，字段名大小写精确匹配。
重复字段、非法类型、重复创建集合都会失败。
未声明 `_id` 时自动补在首位，类型为必填、不可 null 的 string。
显式 `_id` 必须具有相同约束，输入中缺省时仍会自动生成；结构体的空字符串或 nil 指针 `_id` 也会自动生成。Map 中显式提供的 `_id` 必须是非空、有效 UTF-8 字符串。生成的 ID 保存在数据库中，不回写输入结构体。
`_id` 字段和内置索引都不能修改或删除。

自动 `_id` 为 128 bit：前 64 bit 是大端 Unix 毫秒时间戳，后 64 bit 来自 `crypto/rand`，
输出为 32 个小写十六进制字符（32 字节字符串），不含 `-` 分隔符。
它采用时间前缀布局，不设置 UUID 版本位或变体位。
不同毫秒的 ID 字典序与时间戳顺序一致；解码后的前 8 字节可读取生成时间。
同一毫秒内的随机部分和系统时钟回拨也不提供单调递增保证。
唯一约束仍会检查碰撞，冲突时返回错误。

| 约束 | 缺失 | null | 有值 |
| --- | --- | --- | --- |
| 默认可选、不可 null | 允许 | 拒绝 | 校验类型 |
| Required | 拒绝 | 取决于 Nullable | 校验类型 |
| Nullable | 取决于 Required | 允许 | 校验类型 |

```go
// 批次全部成功才发布；失败保留原 Schema、行和索引。
err = users.Alter(ctx, []docdb.Field{
    {Name: "photo", Type: docdb.TypeBytes, Nullable: true},
    {Op: docdb.Mod, Name: "name", Type: docdb.TypeString, Nullable: true},
})
```

Add 追加末尾，Mod 按 Name 定位并保持位置，Del 删除。
同一批次禁止重复操作一个字段。Mod 不能改名。
有记录时不允许改变 Type 或新增必填字段；修改 Required、Nullable 必须通过现有数据校验。
新增可选字段在已有记录中保持缺失。删除字段前必须先删除它的用户索引。

## 支持的类型与二进制布局

| FieldType | 返回 Go 类型 | 槽位字节数 |
| --- | --- | --- |
| TypeInt / TypeUint | int / uint | 8 |
| TypeInt8 / TypeUint8 | int8 / uint8 | 1 |
| TypeInt16 / TypeUint16 | int16 / uint16 | 2 |
| TypeInt32 / TypeUint32 | int32 / uint32 | 4 |
| TypeInt64 / TypeUint64 | int64 / uint64 | 8 |
| TypeFloat32 / TypeFloat64 | float32 / float64 | 4 / 8 |
| TypeBool | bool | 1 |
| TypeString | string | 8，offset + length |
| TypeBytes | []byte | 8，offset + length |

不支持 uintptr、嵌套对象、通用数组或切片字段。
`[]byte(nil)` 输入表示 null，非 nil 空切片表示空 bytes。
缺失、null、零值分别编码；bytes 不隐式当成通用数组。

```text
一行 []byte
┌─────────────────┬─────────────────────────┬─────────────────┐
│ 每字段 2 bit 状态 │ 固定槽位，按 Schema 排列 │ string/bytes 内容│
└─────────────────┴─────────────────────────┴─────────────────┘
 00 缺失             小端整数、float、bool      原始字节
 01 null             或 uint32 offset/length    无字段名/类型
 10 有值             offset 相对行起点          无 Schema 版本
 11 非法
```

布局按集合定义预计算。长度和偏移必须在 uint32 范围内。
读取会检查状态、边界、布尔值、有限浮点和紧凑变长区；损坏行返回错误。
固定字段更新复制原行再修改槽位；变长字段更新重新编码为紧凑行。
Schema 变更重新构建行和索引，在日志同步成功后一起替换。

数值输入允许精确转换，存储及 Map 返回类型由 Schema 决定。
例如 int8 字段接受 `127.0`，拒绝 `128`、`1.1`；float32 拒绝不可精确表示的 float64 `0.1`。
拒绝 NaN、Inf、溢出和精度损失。
整数比较不经过 float64，能区分 `int64(1<<53)` 和 `int64(1<<53+1)`。

## 结构体与 Map

Insert 接受结构体、结构体指针和 `Map`，一批中可以混用。
切片不会自动展开；已有 `[]Map` 请逐条转入 `[]any` 后使用 `values...`。
未知字段、nil 文档、重复标签映射、非法类型或约束冲突使整批失败。

结构体只处理导出字段。`docdb:"name"` 改名，`docdb:"-"` 忽略；
没有标签时使用 Go 字段名。匿名嵌入字段不展开，不支持 `omitempty`。
支持指向受支持类型的单层指针表示 null。

Find 支持非 nil 的结构体、`Map`、标量及 `[]T`、`[]*T`、`[]Map` 指针。单值目标读取排序和跳过后的第一行，空结果返回 `ErrNotFound`；标量目标要求选择一个字段。`One` 和 `Scan` 使用同样的目标类型，但将 Limit 设为 1。
结构体可以只声明部分 Schema 字段，声明不存在的字段则报错。
缺失、null、未投影字段输出零值，指针输出 nil；Map 保留缺失和 null 的区别。
结构体直接从 bytes 写入，全部成功后才替换目标切片；无结果返回非 nil 空切片。
字符串、bytes、过滤条件和自定义操作符参数与内部存储隔离。

结构体字段元数据按 reflect.Type 全局缓存；Schema 到目标类型的映射按集合缓存。
Schema 替换时同时替换映射缓存，支持并发读取，不使用 unsafe。

## 过滤、排序与投影

Filter 在构造时复制条件，验证错误在 Find 返回；查询对象不改变集合。
Update、Delete 直接接受过滤 Map，不接受分页或投影选项。

| 条件 | 操作符 |
| --- | --- |
| 比较 | OpEq、OpNe、OpGt、OpGte、OpLt、OpLte |
| 集合条件 | OpIn、OpNin，参数为查询值数组 |
| 字段 | OpExists、OpType、OpRegex |
| 逻辑 | OpAnd、OpOr、OpNor，参数为过滤数组；字段上的 OpNot |
| 查询选项 | OpSelect、OpGroup、OpSort、OpSkip、OpLimit |

```go
var rows []docdb.Map
err = users.Filter(docdb.Map{
    docdb.OpAnd: []docdb.Map{
        {"age": docdb.Map{docdb.OpGte: 18}},
        {"name": docdb.Map{docdb.OpRegex: "^A"}},
    },
    docdb.OpSelect: []docdb.SelectField{{Field: "name"}, {Field: "age"}},
    docdb.OpSort: []docdb.SortField{{Field: "age", Direction: docdb.OpDesc}},
}).Find(ctx, &rows)
```

`One` 和 `Pluck` 可获取单条记录或单个字段：

```go
var user User
err = users.Filter(docdb.Map{"age": docdb.Map{docdb.OpGte: 18}}).One(ctx, &user)
if errors.Is(err, docdb.ErrNotFound) { /* 没有匹配记录 */ }

var names []string
err = users.Filter(docdb.Map{docdb.OpSort: []docdb.SortField{{Field: "name", Direction: docdb.OpAsc}}}).Pluck(ctx, "name", &names)
```

`One` 和 `Scan` 复用 `Find` 并将 Limit 设为 1，保留其他查询选项且不修改原查询。单值目标无匹配时返回 `ErrNotFound`，不修改目标；切片目标最多包含一行。
`Pluck` 接受支持类型（或指针、`any`）的切片指针，普通查询只提取指定字段，分组查询从结果中提取字段；保留过滤、排序、Skip 和 Limit；字段缺失或 null 对应零值，指针对应 nil。无匹配时返回非 nil 空切片，字段不存在或类型不兼容返回错误，失败不修改目标。
两个方法都不会修改原 Query；排序和分页规则与 Find 相同。

也可以使用链式构造器生成查询：

```go
query := users.Filter(nil).
    Where(docdb.Map{"age": docdb.Map{docdb.OpGte: 18}}).
    Select(docdb.SelectField{Field: "name"}, docdb.SelectField{Field: "age"}).
    Sort("age", docdb.OpDesc).
    Skip(0).Limit(10)
var usersPage []docdb.Map
err = query.Find(ctx, &usersPage)
```

`Filter` 返回的 `Query` 支持链式调用：多次 `Where` 与原过滤条件用 AND 组合，`Select` 和 `Group` 覆盖之前的选择项和分组字段；多次 `Sort` 按调用顺序增加排序字段。每个链式方法返回新的查询，原查询可继续复用。

多字段排序按照 `[]SortField` 中的顺序执行，方向使用 `OpAsc` 或 `OpDesc`。排序作用于输出字段和别名，缺失/null 排在升序开头、降序末尾。普通查询的同值保持源记录的 `_id` 顺序。Skip、Limit 为非负整数，Limit=0 表示不限制。
`$regex` 接受正则表达式字符串或预先编译的 `*regexp.Regexp`。字符串在每次查询执行时编译并在该次执行中复用；预编译正则可跨多次执行复用。
`$type` 只接受表中的类型字符串及 `null`，按实际存储类型匹配。
查询表达式最多嵌套 100 层，循环条件返回错误。

可用 `db.RegisterOperator("$custom", fn)` 注册自定义字段谓词。
谓词签名为 `func(value any, exists bool, operand any) (bool, error)`：

- `value` 是当前记录中被查询字段的值，类型由 Schema 决定；字段缺失或值为 null 时均为 `nil`。
- `exists` 表示字段是否存在：缺失时为 `false`，显式存储 null 时为 `true`。
- `operand` 是查询中操作符右侧的参数，例如 `{"$prefix": "A"}` 中的 `"A"`。
- 返回 `true` 表示当前记录匹配；返回 `error` 会终止整个操作。

例如，为字符串字段注册前缀匹配操作符（需导入 `fmt` 和 `strings`）：

```go
err = db.RegisterOperator("$prefix", func(value any, exists bool, operand any) (bool, error) {
    prefix, ok := operand.(string)
    if !ok {
        return false, fmt.Errorf("$prefix requires a string operand")
    }
    if !exists || value == nil {
        return false, nil
    }
    text, ok := value.(string)
    return ok && strings.HasPrefix(text, prefix), nil
})
if err != nil {
    return err
}

var rows []docdb.Map
err = users.Filter(docdb.Map{
    "name": docdb.Map{"$prefix": "A"},
}).Find(ctx, &rows)
```

对每条记录，上例的 `value` 是该记录的 `name`，`exists` 表示它是否包含 `name`，`operand` 是 `"A"`。
不能覆盖内置操作符；自定义谓词接收隔离的原生类型值，返回错误会终止查询。
回调在查询持锁期间执行，不能直接或间接调用同一数据库的方法；自定义 Codec 也有相同限制。例如，查询 `users` 时，谓词内再次调用 `users.Insert` 会等待外层查询释放锁，而外层查询又在等待谓词返回，造成死锁。应让回调只处理传入的数据，待查询结束后再根据结果执行数据库操作。

普通查询没有事务句柄；即使向回调传入句柄，也不能单靠它解决读锁升级或查询期间修改数据的语义问题。需要跨集合一致性时，应在事务中按顺序执行查询和写入，不要从回调中重入数据库。

## 索引

每字段最多一个用户索引，内置 `_id` 索引不在 `Indexes(ctx)` 结果中。

| 类型 | 实现与用途 |
| --- | --- |
| IndexHashTable | 等值哈希表 |
| IndexSkipTable | 有序键跳表，等值和范围 |
| IndexUnique | 有唯一约束的有序跳表 |
| IndexInvertedRoaring | 稀疏/稠密位图容器，等值查询 |

```go
err = users.Index(ctx, docdb.Index{Field: "name", Type: docdb.IndexHashTable})
err = users.Index(ctx, docdb.Index{Op: docdb.Mod, Field: "name", Type: docdb.IndexUnique})
indexes, err := users.Indexes(ctx)
err = users.Index(ctx, docdb.Index{Op: docdb.Del, Field: "name"})
```

Mod、Del 仅按 Field 定位。索引变更复用现有行和未变更索引；Mod 先构建替代索引，唯一值冲突时保留原索引。
缺失字段不进入索引；null 是一个实际索引值，唯一索引中最多允许一个 null。
bytes 使用内容索引，数值键使用保留排序和精度的编码。
简单字段条件使用候选集，其他条件回退到扫描；结果仍由过滤器检查。

## 更新、删除与事务

```go
n, err := users.Update(ctx, docdb.Map{"_id": "ada"}, docdb.Map{
    "age": docdb.Map{docdb.OpInc: 1},
    "name": docdb.Map{docdb.OpSet: "Ada Lovelace"},
})
n, err = users.Delete(ctx, docdb.Map{"age": docdb.Map{docdb.OpLt: 18}})
```

支持直接赋值、OpSet、OpUnset、OpInc、OpDcr。一个字段最多一个更新操作符。
整数增减检查溢出；缺失的数值字段从零开始，null 不能参与增减。
不能更新 `_id`。每次批量操作均原子发布。

```go
err = db.Transaction(ctx, func(tx *docdb.Tx) error {
    if _, err := tx.Collection("users").Update(ctx,
        docdb.Map{"_id": "ada"}, docdb.Map{"age": 30}); err != nil {
        return err
    }
    return tx.Collection("events").Insert(ctx, docdb.Map{"message": "updated"})
})
```

事务涉及的集合都须事先 Create。事务暂存 bytes，查询和聚合能看到暂存结果。
读取优先查暂存修改，再查已提交记录；删除标记会隐藏原记录，遍历时不构建整表副本。
逐条 Insert 的重复 ID 检查只查暂存区和基础记录表；Update、Delete 仍按过滤条件扫描可见记录。
同一记录的多次修改合并为最终状态，新插入后又删除的记录不写入日志。
跨集合提交共用一条数据日志，统一 Write + Sync 后发布；回调错误、取消、唯一约束或写入失败都不发布暂存数据。
唯一约束在事务提交时校验，允许在事务中交换两个记录的唯一值。
事务持有数据库写锁；不要在回调内调用普通 DB 句柄。
也可手动 `Begin(ctx)`，随后 `Commit()` 或 `Rollback()`。
Schema 的 Create、Alter、Index 不支持事务句柄。

## 聚合

普通查询与聚合都通过 `Filter` 表达，执行顺序为过滤、分组和聚合、投影、排序、Skip、Limit：

```go
var rows []docdb.Map
err = users.Filter(docdb.Map{
    "age": docdb.Map{docdb.OpGte: 18},
    docdb.OpGroup: []string{"department", "role"},
    docdb.OpSelect: []docdb.SelectField{
        {Field: "department"}, {Field: "role"},
        {Field: "*", Alias: "total", Op: docdb.OpCount},
        {Field: "age", Alias: "ages", Op: docdb.OpSum},
        {Field: "age", Alias: "average", Op: docdb.OpAvg},
    },
    docdb.OpSort: []docdb.SortField{{Field: "total", Direction: docdb.OpDesc}},
}).Find(ctx, &rows)
```

`SelectField` 的普通字段不设置 `Op`；支持 `OpCount`、`OpSum`、`OpAvg`、`OpMin` 和 `OpMax`。未设置 `Alias` 时输出字段名使用 `Field`。输出名不可重复；未知字段、非法操作以及分组中未列入 `OpGroup` 的普通字段会返回错误。只有聚合项而没有 `OpGroup` 时，所有匹配行组成一个全局分组。

`OpCount` 的 `Field` 为 `"*"` 时统计所有行，指定字段时只统计非缺失、非 null 的值。空输入的全局计数为 0，其他聚合为 null；带分组的空输入返回空结果。Sum 返回 int64、uint64 或 float64 并检查溢出；Avg 以精确有理数计算，最终转换为 float64；Min/Max 保留源数值类型。非数值参与数值聚合时返回错误。

单列查询可以直接将第一行写入标量，`Find`、`Scan` 和 `One` 均可使用：

```go
var total int
err = users.Filter(docdb.Map{
    docdb.OpSelect: []docdb.SelectField{{Field: "*", Op: docdb.OpCount}},
}).Find(ctx, &total)
```

标量查询要求恰好一个选择项，三个方法均读取第一行；无结果返回 `ErrNotFound`。缺失或 null 写入零值，数值转换必须精确；错误时不修改目标。

`Find`、`One` 和 `Pluck` 均支持聚合。`Pluck` 在分组查询中从最终结果提取输出字段或别名，不改变聚合选择项。查询句柄复制输入表达式，可重复使用。

## 日志、快照与故障

```mermaid
flowchart LR
    A[Create / Alter / Index] --> B[校验并构建新布局、行和索引]
    B --> C[Schema 变更日志：保留 Op]
    D[数据写入 / 跨集合事务] --> E[校验并暂存二进制行]
    E --> F[数据日志：携带 bytes]
    C --> G[内部二进制编码 + 可选 Codec + 长度和 CRC]
    F --> G
    G --> H[Write + Sync]
    H --> I[一起发布内存状态]
    I --> J[Compact：当前完整定义 + rows]
    J --> K[临时文件 Sync、Rename、目录 Sync]
    L[Open] --> M[按日志顺序重放 Schema 和数据]
```

格式标识为 `DDB` 加格式字节 `2`，保留长度与头部/载荷 CRC 封装。
这个字节是文件格式标识，与 Schema 版本无关。
内部以二进制编码日志和快照，Schema 元数据使用 JSON，行的 `[]byte` 直接保存在二进制记录中；默认不使用外部 Codec。
尾部不完整记录可截断恢复；完整但校验错误、行损坏或 Schema 日志非法则返回错误。

```go
db, err := docdb.Open("data.db",
    docdb.WithCodec("zip", docdb.GzipCodec{}),
    docdb.WithCompactionThreshold(0.5),
)
```

`Codec` 提供 `Encode([]byte) ([]byte, error)` 和 `Decode([]byte) ([]byte, error)`，
后者必须还原前者的原始 bytes，可用于压缩或认证加密。每次重开都必须使用 `WithCodec` 注册文件用过的 Codec；
它也会用于新写入的记录。GzipCodec 会压缩大于 8 KiB 的二进制记录。

**兼容性：** Codec 接口和记录格式已变更；已有自定义实现需要改为 bytes 接口，旧数据文件不能直接读取。

### 备份

`db.Buckup(ctx, writer)` 从内存中的已提交状态生成快照，写入 docdb 文件格式；快照包含当前集合定义、索引定义和行数据，不包含历史日志或未提交事务。恢复时将输出保存到独立文件，并使用 `docdb.Open` 打开：

```go
file, err := os.OpenFile("backup.db", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
if err != nil { return err }
err = db.Buckup(ctx, file)
closeErr := file.Close()
if err != nil { return err }
if closeErr != nil { return closeErr }

backup, err := docdb.Open("backup.db")
if err != nil { return err }
defer backup.Close()
```

快照使用当前数据库配置的 Codec；恢复时须提供对应的 `WithCodec`。备份不会关闭或同步传入的 writer；写入失败或取消时目标可能不完整，调用者负责处理。不要将当前数据库文件作为目标。

快照序列化和写入 writer 期间独占数据库锁，输出是备份时的一致状态。序列化需要额外内存，内存占用随快照大小增长。取消会在获取锁后、序列化后和分块写入之间检查，无法中断正在执行的 Codec 或 writer 调用。不要在数据库事务回调中调用该数据库的 `Buckup`，writer 也不能直接或间接调用同一数据库，否则会死锁。

文件大于 32 MiB 且过期比例达到阈值时尝试自动压实，也可显式 `db.Compact()`。
压实保存完整当前 Schema、全部行和用户索引定义，重开时重建索引。
写入或 Sync 失败后拒绝继续写，保留已发布内存供读取，应关闭并重开以确认磁盘结果。
与一般 WAL 一样，Sync 返回错误不能证明对应字节一定没有落盘。
自动压实失败不撤销已成功提交的数据。

## 验证

```sh
go test ./encoding/docdb/...
go test -race ./encoding/docdb/...
go vet ./encoding/docdb/...
staticcheck ./encoding/docdb/...
DOCDB_BENCH=1 go test ./encoding/docdb -run '^TestStorageBenchmark$' -v -count=1
```

测试覆盖类型边界、精确转换、null/缺失、畸形行、反射映射、结果隔离、
Schema/索引迁移回滚、跨集合事务、写入故障、自定义 Codec、重放、快照和无效文件头校验。
回归测试还覆盖 UTF-8 元数据、空值排序和大整数平均值。
对比基线及测量限制见 [BENCHMARK.md](BENCHMARK.md)，不承诺未经测量的性能收益。

带 context 的操作会在取得锁后检查取消，但等待锁本身不能被 context 中断。取消也不能强制中断用户回调、文件 Write/Sync 或其他正在持锁执行的操作，因此截止时间不是整个操作耗时的硬上限。日志写入开始后，操作会等待写入和同步完成，并根据实际结果提交或报告错误。
