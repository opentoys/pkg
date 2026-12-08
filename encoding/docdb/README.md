# docdb

基于 Go 标准库的单文件内存文档数据库，数据按 Schema 编码并通过日志持久化。需要 Go 1.22 或更高版本。

## 创建、写入和查询

```go
import (
    "context"
    "errors"
    "os"
    "regexp"

    "github.com/opentoys/pkg/encoding/docdb"
)

ctx := context.Background()
db, err := docdb.Open("data.db")
if err != nil { return err }
defer db.Close() // 生产程序也应检查 Close 的错误

users := db.Collection("users") // 获取集合句柄；新集合还需创建 Schema
err = users.Create(ctx, docdb.Schema{
    Fields: []docdb.Field{
        {Name: "name", Type: docdb.TypeString, Nullable: true}, // 字段可以为 null
        {Name: "age", Type: docdb.TypeInt},                    // 字段可缺失，但不可为 null
    },
    Indexes: []docdb.Index{{Field: "age", Type: docdb.IndexSkipTable}}, // age 的有序索引
})
if err != nil { return err }

type User struct {
    ID   string  `docdb:"_id"`
    Name *string `docdb:"name"`
    Age  int     `docdb:"age"`
}
name := "Ada"

// 支持结构体、指针和 Map；批量直接传切片，整批原子提交。
err = users.Insert(ctx, []any{
    User{ID: "ada", Name: &name, Age: 28},
    docdb.Map{"age": 17}, // 未指定 _id 时自动生成
})
if err != nil { return err }

var adults []User
err = users.Filter(docdb.Map{
    "age": docdb.Map{docdb.OpGte: 18}, // 过滤出 age >= 18 的记录
    docdb.OpSort: []docdb.SortField{{Field: "age", Direction: docdb.OpDesc}}, // 年龄降序
    docdb.OpLimit: 10, // 最多返回 10 条
}).Find(ctx, &adults) // 将结果写入切片
if err != nil { return err }
```

运行完整示例：`go run ./encoding/docdb/cmd`。

## Schema 与字段

`Create` 接受 `Add` 字段。普通字段默认可缺失、不可为 null；字段名必须是非空的有效 UTF-8，不能以 `$` 开头。

```go
accounts := db.Collection("accounts") // 创建新的集合句柄
err = accounts.Create(ctx, docdb.Schema{
    Fields: []docdb.Field{
        {Name: "name", Type: docdb.TypeString, Required: true}, // 必须提供 name
        {Name: "note", Type: docdb.TypeString, Nullable: true}, // note 允许为 null
    },
})
type Profile struct {
    ID   string  `docdb:"_id"`
    Name string  `docdb:"name"`
    Note *string `docdb:"note"`
}
profiles := db.Collection("profiles")       // 获取另一个集合句柄
err = profiles.AutoSchema(ctx, Profile{})  // 从结构体标签推断 Schema
err = users.Alter(ctx, []docdb.Field{
    {Name: "photo", Type: docdb.TypeBytes, Nullable: true}, // Add，追加字段
    {Op: docdb.Mod, Name: "name", Type: docdb.TypeString, Nullable: true}, // 修改已有字段
})
```

未声明的 `_id` 自动添加为必填、不可 null 的字符串字段，不可修改或删除。自动 ID 是时间戳前缀加随机数，长度为 32 个小写十六进制字符；同一毫秒或时钟回拨时不保证单调，也不会回写到输入结构体。

`AutoSchema` 对已有集合只追加缺失字段；类型或 null 约束冲突时返回错误，不创建用户索引。`Alter` 的 `Mod` 按字段名定位，删除字段前需先删除用户索引；有记录时不能更改字段类型或新增必填字段。

支持的字段类型如下；不支持嵌套对象、`uintptr` 和通用数组/切片，`[]byte` 是特例。

| Schema 类型 | Go 类型 |
| --- | --- |
| `TypeInt`、`TypeInt8`、`TypeInt16`、`TypeInt32`、`TypeInt64` | `int`、`int8`、`int16`、`int32`、`int64` |
| `TypeUint`、`TypeUint8`、`TypeUint16`、`TypeUint32`、`TypeUint64` | `uint`、`uint8`、`uint16`、`uint32`、`uint64` |
| `TypeFloat32`、`TypeFloat64` | `float32`、`float64` |
| `TypeBool`、`TypeString`、`TypeBytes` | `bool`、`string`、`[]byte` |

`[]byte(nil)` 表示 null，非 nil 空切片表示空 bytes。数值写入必须能精确转换到字段类型，例如 `int8` 接受 `127.0`，拒绝 `128` 和 `1.1`；不接受 NaN、Inf 和精度损失。数值比较保留精度，能区分 `int64(1<<53)` 和 `int64(1<<53+1)`。

## 结构体与查询结果

```go
type User struct {
    ID     string  `docdb:"_id"`
    Name   *string `docdb:"name"` // 单层指针可表示 null
    Age    int     `docdb:"age"`
    Ignore string  `docdb:"-"`
}
var rows []docdb.Map
err = users.Filter(nil).Find(ctx, &rows) // 也支持 []User、[]*User

var user User
err = users.Filter(docdb.Map{"_id": "ada"}).Find(ctx, &user)
if errors.Is(err, docdb.ErrNotFound) { /* 没有匹配行 */ }

var one docdb.Map
err = users.Filter(nil).One(ctx, &one) // One 和 Scan 将 Limit 设为 1

var names []*string
err = users.Filter(nil).Pluck(ctx, "name", &names)
```

结构体只处理导出字段；没有标签时使用 Go 字段名，不展开匿名字段，也不支持 `omitempty`。无投影时结构体的未知字段会报错。

单值目标读取排序和 Skip 之后的第一行，无结果返回 `ErrNotFound`；切片无结果返回非 nil 空切片。缺失或 null 对应零值，指针对应 nil；Map 保留缺失和 null 的区别。查询失败不修改目标。

## 过滤、投影与排序

比较操作符包括 `OpEq`、`OpNe`、`OpGt`、`OpGte`、`OpLt`、`OpLte`；还支持 `OpIn`、`OpNin`、`OpExists`、`OpType`、`OpRegex` 及 `OpAnd`、`OpOr`、`OpNor`、`OpNot`。

```go
pattern := regexp.MustCompile("^A") // OpRegex 也接受字符串
query := users.Filter(docdb.Map{
    docdb.OpAnd: []docdb.Map{
        {"age": docdb.Map{docdb.OpGte: 18}},        // 年龄不小于 18
        {"name": docdb.Map{docdb.OpRegex: pattern}}, // 名称匹配预编译正则
    },
    docdb.OpSelect: []docdb.SelectField{{Field: "name"}, {Field: "age"}}, // 选择输出字段
    docdb.OpSort: []docdb.SortField{{Field: "age", Direction: docdb.OpDesc}}, // 按 age 降序
    docdb.OpSkip: 0,   // 跳过的结果数
    docdb.OpLimit: 10, // 最多返回的结果数；0 表示不限制
})
var rows []docdb.Map
err = query.Find(ctx, &rows)

page := query.Where(docdb.Map{"age": docdb.Map{docdb.OpLt: 65}}). // 增加 AND 条件
    Select(docdb.SelectField{Field: "name"}, docdb.SelectField{Field: "age"}). // 选择输出字段
    Sort("name", docdb.OpAsc).Skip(0).Limit(10) // 追加排序并设置分页
err = page.Find(ctx, &rows) // 执行新查询，原 query 不变
```

`Select` 和 `Group` 覆盖原选项；`Sort` 按调用顺序追加字段，排序作用于投影后的字段或别名。缺失和 null 排在升序开头、降序末尾。`Skip` 和 `Limit` 必须非负。

`OpRegex` 的字符串每次执行时编译一次，预编译正则可跨查询复用；`OpType` 按存储类型匹配。Map 中的条件顺序不固定，逻辑条件不会因已确定结果而跳过后续检查。

### 自定义条件

下面的示例需要导入 `fmt` 和 `strings`：

```go
err = db.RegisterOperator("$prefix", func(value any, exists bool, operand any) (bool, error) {
    // value：当前记录的字段值；缺失和 null 都为 nil。
    // exists：字段存在为 true，显式 null 也为 true。
    // operand：查询中操作符的参数；此例为 "A"。
    prefix, ok := operand.(string)
    if !ok { return false, fmt.Errorf("$prefix requires a string") }
    if !exists || value == nil { return false, nil }
    text, ok := value.(string)
    return ok && strings.HasPrefix(text, prefix), nil
})
if err != nil { return err }
err = users.Filter(docdb.Map{"name": docdb.Map{"$prefix": "A"}}).Find(ctx, &rows)
```

自定义操作符不能覆盖内置操作符；回调执行时持有数据库锁，不得调用同一数据库的方法。目前注册任意自定义操作符后，索引候选优化会关闭。

## 索引

`IndexHashTable` 用于等值查询，`IndexSkipTable` 支持等值及范围查询，`IndexUnique` 是唯一有序索引，`IndexInvertedRoaring` 是位图等值索引。

```go
err = users.Index(ctx, docdb.Index{Field: "name", Type: docdb.IndexHashTable}) // 创建索引
err = users.Index(ctx, docdb.Index{Op: docdb.Mod, Field: "name", Type: docdb.IndexUnique}) // 替换索引
indexes, err := users.Indexes(ctx) // 获取用户索引
err = users.Index(ctx, docdb.Index{Op: docdb.Del, Field: "name"}) // 删除索引
```

每字段最多一个用户索引，`_id` 的内置索引不出现在 `Indexes` 中。缺失字段不进入索引；null 是实际索引值，唯一索引最多允许一个 null。索引提供候选记录后，仍会执行完整过滤。

## 更新、删除与事务

```go
n, err := users.Update(ctx, docdb.Map{"_id": "ada"}, docdb.Map{
    "age": docdb.Map{docdb.OpInc: 1}, // age 增加 1
    "name": docdb.Map{docdb.OpSet: "Ada Lovelace"}, // 替换 name
})
n, err = users.Delete(ctx, docdb.Map{"age": docdb.Map{docdb.OpLt: 18}}) // 删除未成年人

err = db.Transaction(ctx, func(tx *docdb.Tx) error {
    if _, err := tx.Collection("users").Update(ctx,
        docdb.Map{"_id": "ada"}, docdb.Map{"age": 30}); err != nil {
        return err
    }
    return tx.Collection("events").Insert(ctx, docdb.Map{"message": "updated"})
})
```

更新支持直接赋值及 `OpSet`、`OpUnset`、`OpInc`、`OpDcr`，不能更新 `_id`。数值增减检查溢出；缺失字段从零开始，null 不能增减。

事务涉及的集合须事先创建。事务查询可见暂存修改，跨集合变更在日志 Sync 后一起发布；唯一约束在提交时检查。事务持有数据库写锁，回调内不得调用普通 DB 句柄。

也可以分步管理事务：

```go
tx, err := db.Begin(ctx) // 开始事务并持有数据库写锁
if err != nil { return err }
defer func() { _ = tx.Rollback() }() // 未提交时回滚；已关闭时忽略错误

_, err = tx.Collection("users").Update(ctx,
    docdb.Map{"_id": "ada"}, docdb.Map{"age": 30}) // 使用事务句柄修改
if err != nil { return err } // 延迟执行的 Rollback 会释放锁

err = tx.Collection("events").Insert(ctx, docdb.Map{"message": "updated"}) // 暂存第二个集合的修改
if err != nil { return err }

if err = tx.Commit(); err != nil { return err } // 提交全部修改并释放锁
```

`Commit` 成功或失败后都会关闭事务并释放锁；`Rollback` 放弃暂存修改并释放锁。事务句柄仅供单个 goroutine 顺序使用。

## 分组与聚合

执行顺序固定为过滤、分组和聚合、投影、排序、Skip、Limit。

```go
var stats []docdb.Map
err = users.Filter(docdb.Map{
    "age": docdb.Map{docdb.OpGte: 18}, // 先过滤原始记录
    docdb.OpGroup: []string{"name"}, // 按名称分组
    docdb.OpSelect: []docdb.SelectField{
        {Field: "name"}, // 普通字段必须在 OpGroup 中
        {Field: "*", Alias: "total", Op: docdb.OpCount},     // 每组总行数
        {Field: "age", Alias: "ages", Op: docdb.OpSum},       // 每组年龄之和
        {Field: "age", Alias: "average", Op: docdb.OpAvg},    // 每组平均年龄
        {Field: "age", Alias: "minimum", Op: docdb.OpMin},    // 最小年龄
        {Field: "age", Alias: "maximum", Op: docdb.OpMax},    // 最大年龄
    },
    docdb.OpSort: []docdb.SortField{{Field: "total", Direction: docdb.OpDesc}},
}).Find(ctx, &stats)

var total int
err = users.Filter(docdb.Map{
    docdb.OpSelect: []docdb.SelectField{{Field: "*", Op: docdb.OpCount}},
}).Find(ctx, &total) // 单列结果可直接写入标量；One/Scan 也支持

var counts []int64
err = users.Filter(docdb.Map{
    docdb.OpGroup: []string{"name"},
    docdb.OpSelect: []docdb.SelectField{{Field: "*", Alias: "total", Op: docdb.OpCount}},
}).Pluck(ctx, "total", &counts) // 从最终分组结果提取字段，不改变选择项
```

未指定 `OpGroup` 且只有聚合项时，所有匹配行组成一个全局分组。`Count("*")` 统计所有行，指定字段时仅统计非缺失、非 null 的值。空输入的全局 Count 为 0、其他聚合为 null；带分组时返回空切片。`Sum` 检查溢出，`Avg` 精确累加后转换为 float64，`Min`/`Max` 保留源数值类型。

## 持久化、压实与备份

```go
db, err := docdb.Open("data.db",
    docdb.WithCodec("zip", docdb.GzipCodec{}), // 可选；重开时注册相同 Codec
    docdb.WithCompactionThreshold(0.5),          // 默认 0.5
)

err = db.Compact() // 写入当前 Schema、行和索引定义，再原子替换文件
```

`Open` 独占数据库文件，`Close` 或进程退出后释放锁；普通读取可并发，写入、事务、压实、备份和关闭会独占数据库。Codec 的 `Decode` 必须还原 `Encode` 的原始字节，重开时需注册相同 Codec。

文件超过 32 MiB 且过期比例达到阈值时会尝试自动压实。写入或 Sync 失败后拒绝继续写入，应关闭并重开以确认磁盘状态；Sync 错误不能证明数据一定没有落盘。尾部不完整记录可截断恢复，完整记录校验错误则返回错误。

### 备份与恢复

`Buckup` 将已提交的集合定义、索引定义和行写入 `io.Writer`；`Compact` 复用相同的写入路径。输出先包含一条集合定义快照，再分批写入数据记录，历史日志和未提交事务不会写入备份。每批最多 10,000 行，按约 1 MiB 的数据量提前切分；单行超过该大小时单独写入。Codec 按记录调用，额外编码内存随批次大小增长，但集合定义和单条大记录仍可能超过这个限制。

```go
func backupDB(ctx context.Context, db *docdb.DB, path string) (err error) {
    f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600) // 创建新备份文件
    if err != nil { return err }
    defer func() {
        if closeErr := f.Close(); err == nil { err = closeErr }
    }()
    if err = db.Buckup(ctx, f); err != nil { return err } // 将快照写入文件
    return f.Sync() // Buckup 不关闭或同步 writer
}

err = backupDB(ctx, db, "backup.db")
if err != nil { return err } // 必须丢弃不完整备份，不要交给 Open

// 备份采用源数据库配置的 Codec；恢复时提供对应的 WithCodec。
restored, err := docdb.Open("backup.db", docdb.WithCodec("zip", docdb.GzipCodec{}))
if err != nil { return err }
defer restored.Close()
var rows []docdb.Map
err = restored.Collection("users").Filter(nil).Find(ctx, &rows)
```

只有 `Buckup` 成功返回且目标已成功同步和关闭，才能将其作为备份使用。中途失败的文件可能含有完整的前几批记录，而 `Open` 可能将其当作可恢复文件打开；它不代表完整备份。压实使用临时文件，全部批次写入并同步后才替换原文件。

恢复时会根据快照定义重建索引。不要使用当前打开的数据库文件作为备份目标。`Buckup` 在序列化和写入 writer 期间独占锁；writer 不得回调同一数据库，事务回调内也不能备份，否则会死锁。编码和 Codec 的额外内存主要受批次大小影响，取消不能中断正在执行的 Codec 或 Write。

## 错误处理

固定错误及带上下文的 docdb 错误都使用 `*docdb.DocdbError`，并在 [errors.go](errors.go) 中提供公开标识。使用 `errors.As` 判断类型或 `errors.Is` 判断具体错误；错误信息仍包含字段名、操作符或偏移等上下文，底层错误可继续检查。

```go
err := users.Insert(ctx, docdb.Map{"age": "invalid"}) // 触发字段值类型错误
var docErr *docdb.DocdbError
if errors.As(err, &docErr) {                             // 判断是否为 docdb 定义的错误
    // 可通过 docErr.Error() 查看错误信息
}
if errors.Is(err, docdb.ErrFieldValue) {                // 判断字段值错误
    // 处理字段错误；err.Error() 仍包含具体字段名
}

err = db.Buckup(ctx, nil)                                // writer 不能为空
if errors.Is(err, docdb.ErrNilBackupWriter) {            // 判断固定错误
    // 处理无效参数
}
```

`context`、系统 I/O、自定义操作符及 Codec 返回的原始错误保留原来的错误链，可用其自身的错误类型或值判断。

## 验证

```sh
go test ./encoding/docdb/...
go test -race ./encoding/docdb/...
go vet ./encoding/docdb/...
staticcheck ./encoding/docdb/...
DOCDB_BENCH=1 go test ./encoding/docdb -run '^TestStorageBenchmark$' -v -count=1
```

带 context 的操作在取得锁后检查取消；等待锁、正在执行的用户回调或文件 Write/Sync 不能被取消强制中断，因此截止时间不是整个操作耗时的硬上限。

性能对比及测量限制见 [BENCHMARK.md](BENCHMARK.md)。
