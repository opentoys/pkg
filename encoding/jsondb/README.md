# jsondb

单文件嵌入式文档库，只依赖 Go 标准库。每个文件只能由一个 DB 实例或进程打开，没有文件锁。[性能实测](BENCHMARKS.md)。

- [快速开始](#快速开始)
- [配置与 Codec](#配置与-codec)
- [插入与读取](#插入与读取)
- [查询条件](#查询条件)
- [排序分页与投影](#排序分页与投影)
- [更新与删除](#更新与删除)
- [索引](#索引)
- [自定义操作符](#自定义操作符)
- [聚合](#聚合)
- [事务](#事务)
- [落盘回放与压实](#落盘回放与压实)

## 快速开始

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/opentoys/pkg/encoding/jsondb"
)

func main() {
    if err := run(); err != nil {
        log.Fatal(err)
    }
}

func run() error {
    db, err := jsondb.Open("data.jdb",
        jsondb.WithMemCodec(jsondb.JSONMemCodec{}),
        jsondb.WithDiskCodec("jsonzip", jsondb.JsonZip{}),
    )
    if err != nil {
        return err
    }
    defer db.Close()

    ctx := context.Background()
    users := db.Collection("users")
    if err := users.Insert(ctx,
        jsondb.Map{"_id": "alice", "name": "Alice", "age": 20},
        jsondb.Map{"_id": "bob", "name": "Bob", "age": 25},
    ); err != nil {
        return err
    }

    rows, err := users.Find(ctx, jsondb.Map{
        "age": jsondb.Map{"$gte": 18},
        "$sort": jsondb.Map{"age": -1},
        "$select": jsondb.Select{"name": true, "age": true},
    })
    if err != nil {
        return err
    }
    fmt.Println(rows)
    return nil
}
```

完整示例用于新文件；重复运行会遇到相同 `_id`。后续片段位于返回 `error` 的函数内，已创建 `ctx`、`db`、`users`；按需导入 `fmt`、`strings`。所有 context 参数均不可为 nil。

## 配置与 Codec

两层 Codec 均须显式配置；缺项、nil、typed nil 在访问文件前报错。MemCodec 的 bytes 可以是任意格式，引擎不按 JSON 解析它。

```mermaid
flowchart LR
    API["CRUD Map"] -->|"MemCodec.Encode"| MEM["集合 / _id → 不透明 bytes"]
    MEM -->|"MemCodec.Get"| FIELD["逻辑字段值"]
    MEM -->|"MemCodec.Decode"| OUT["结果 Map / 逻辑记录"]
    OUT -->|"DiskCodec.Encode"| AOF["AOF / 快照"]
    AOF -->|"DiskCodec.Decode"| RECORD["逻辑记录"]
    RECORD -->|"MemCodec.Encode / Set / Delete"| MEM
```

```go
var mem jsondb.MemCodec = jsondb.JSONMemCodec{}
var disk jsondb.DiskCodec = jsondb.JsonZip{}
db, err := jsondb.Open("data.jdb",
    jsondb.WithMemCodec(mem),
    jsondb.WithDiskCodec("jsonzip", disk),
    jsondb.WithCompactionThreshold(0.5), // 可省略，有效范围 (0, 1)
)
if err != nil {
    return err
}
defer db.Close()

plain, err := jsondb.Open("plain.jdb",
    jsondb.WithMemCodec(jsondb.JSONMemCodec{}),
    jsondb.WithDiskCodec("json", jsondb.JSONMemCodec{}),
)
if err != nil {
    return err
}
defer plain.Close()
```

- 两层独立选择；同一文件重开时可以更换 MemCodec。
- 纯 JSON 落盘：显式复用 JSONMemCodec 的 Encode / Decode。

自定义实现遵循以下接口。JSONMemCodec 用标准库 Encode/Decode、GJson 读取字段、SJson 修改字段；JsonZip 在逻辑记录的 JSON 超过 8 KiB 时使用 gzip。

```go
type MemCodec interface {
    Encode(v any) ([]byte, error)
    Decode(data []byte, v any) error
    Get(data []byte, key string) (value any, exists bool, err error)
    Set(data []byte, key string, value any) ([]byte, error)
    Delete(data []byte, key string) ([]byte, error)
}

type DiskCodec interface {
    Encode(v any) ([]byte, error)
    Decode(data []byte, v any) error
}
```

- 逻辑值：float64、string、bool、nil、[]any、map[string]any。
- key 是顶层字面键，"a.b"、"*"、"?"、"#" 均没有路径语义。
- Get 的 exists 必须区分字段缺失与 null；真实错误不能当作缺失。
- Get / Decode 只读，支持并发读取；返回的字段值可能被引擎借用。
- Set / Delete 可以原地修改输入，返回切片是修改后的权威结果。
- 删除缺失字段成功且内容不变；空 bytes 也是合法文档表示。
- 引擎修改前复制 bytes；调用结束后 Codec 不得继续修改相关切片。
- Codec 的错误传给调用方；结果和自定义操作符参数保持数据隔离。

名称写入每条磁盘记录，长度为 1–255 字节且不可重复注册；编码内容改变须换新名称。多次 `WithDiskCodec` 会注册全部名称，最后一项用于新写入和压实。`json` 也没有隐式解码器。

```go
db, err := jsondb.Open("legacy.jdb",
    jsondb.WithMemCodec(jsondb.JSONMemCodec{}),
    jsondb.WithDiskCodec("json", jsondb.JSONMemCodec{}),
    jsondb.WithDiskCodec("jsonzip", jsondb.JsonZip{}),
)
if err != nil {
    return err
}
defer db.Close()
```

- 读取历史 JSON 记录，新记录和压实快照改用 JsonZip。
- 旧 Codec 接口迁移：Marshal / Unmarshal → Encode / Decode。
- 旧 WithCodec 迁移为 WithDiskCodec；读写注册统一使用该选项。
- 每次 Open 还必须补齐 WithMemCodec。
- 编码内容未变可沿用原名称；历史记录封装和版本字节未改变。

## 插入与读取

`Map`、`Select` 分别是 `map[string]any`、`map[string]bool` 的别名。输入和输出保持隔离，数字以 `float64` 表示；集合在首次成功插入时创建。

```go
err := users.Insert(ctx,
    jsondb.Map{"_id": "carol", "name": "Carol", "age": 30},
    jsondb.Map{"name": "Generated ID", "age": 18},
)
if err != nil {
    return err
}

rows, err := users.Find(ctx, nil)
if err != nil {
    return err
}
for _, row := range rows {
    fmt.Println(row["_id"], row["age"])
}

rows, err = users.Find(ctx, jsondb.Map{"profile.name": "Alice"})
if err != nil {
    return err
}
fmt.Println(rows)
```

- 一批文档原子插入；_id 缺省时自动生成，不写回调用方 Map。
- 手动指定的 _id 必须是非空字符串，重复会使整批失败。
- nil 或空过滤器匹配全部文档；未指定排序时按 _id 升序。
- 字段名始终是字面键；不把点号解释为路径。

## 查询条件

条件适用于 Find、Update、Delete 及聚合 `$match`。同一对象内条件取 AND；大小比较只支持同类型的数值或字符串。`{field: {"$exists": true}}` 匹配存在的字段（包括 null），false 匹配缺失字段；参数必须是布尔值。

```go
filters := []jsondb.Map{
    {"status": "active"},                                  // 直接相等
    {"age": jsondb.Map{"$eq": 18}},
    {"status": jsondb.Map{"$ne": "disabled"}},              // 也匹配字段缺失
    {"age": jsondb.Map{"$gt": 18, "$lt": 65}},
    {"age": jsondb.Map{"$gte": 18, "$lte": 65}},
    {"role": jsondb.Map{"$in": []any{"admin", "editor"}}},
    {"role": jsondb.Map{"$nin": []any{"blocked"}}},         // 也匹配字段缺失
    {"name": jsondb.Map{"$regex": "^A"}},
    {"age": jsondb.Map{"$not": jsondb.Map{"$gte": 18}}},
    {"$and": []jsondb.Map{{"active": true}, {"age": jsondb.Map{"$gte": 18}}}},
    {"$or": []jsondb.Map{{"role": "admin"}, {"active": true}}},
    {"$nor": []jsondb.Map{{"role": "blocked"}, {"active": false}}},
    {"tags": jsondb.Map{"$size": 2}},
    {"tags": jsondb.Map{"$size": jsondb.Map{"$gt": 1, "$lte": 5}}},
    {"tags": jsondb.Map{"$include": "go"}},
    {"tags": jsondb.Map{"$include": jsondb.Map{"$regex": "^go"}}},
    {"optional": jsondb.Map{"$type": "null"}},               // 存在且为 null
    {"name": jsondb.Map{"$type": "string"}},
    {"age": jsondb.Map{"$type": "number"}},                 // 或 double
    {"active": jsondb.Map{"$type": "bool"}},                // 或 boolean
    {"profile": jsondb.Map{"$type": "object"}},
    {"tags": jsondb.Map{"$type": "array"}},
}
for _, filter := range filters {
    rows, err := users.Find(ctx, filter)
    if err != nil {
        return err
    }
    fmt.Println(rows)
}
```

- $and / $or / $nor 的数组不能为空。
- $in / $nin 比较完整值，不会自动遍历字段中的数组。
- $size 接受非负整数或上述数值比较；$include 检查数组元素。
- $size / $include 遇到缺失字段或非数组字段时不匹配。

## 排序分页与投影

Find 的选项放在过滤 Map 中。优先筛选，再排序和分页，最后投影；只对最终选中的文档解码。

```mermaid
flowchart LR
    START["索引候选 ID / 扫描 ID"] --> MATCH["Get 字段并匹配"]
    MATCH --> SORT["Get 排序值 / 缓存切片"]
    SORT --> PAGE["skip / limit"]
    PAGE --> DECODE["MemCodec.Decode"]
    DECODE --> RESULT["隔离后的 Map / 字段投影"]
```

```go
rows, err := users.Find(ctx, jsondb.Map{
    "age": jsondb.Map{jsondb.OpGte: 18},
    jsondb.OpSort: jsondb.Map{"age": -1}, // 数字：1 升序、-1 降序
    jsondb.OpSkip: 5,
    jsondb.OpLimit: 10,                  // Find 中 0 表示不限制
    jsondb.OpSelect: jsondb.Select{"name": true, "age": true},
})
if err != nil {
    return err
}
fmt.Println(rows)

rows, err = users.Find(ctx, jsondb.Map{
    "$select": jsondb.Select{"name": true, "_id": true},
})
if err != nil {
    return err
}
fmt.Println(rows)

rows, err = users.Find(ctx, jsondb.Map{
    "$select": jsondb.Select{"password": false},
})
if err != nil {
    return err
}
fmt.Println(rows)
```

- 任意 true：仅保留 true 字段，_id 也不会自动保留。
- 全部 false：排除这些字段；nil 或空 Select 返回全部字段。Select 与普通 Map 均可使用，非对象或非布尔字段值返回错误。
- 布尔排序：true 升序、false 降序；优先使用数字避免歧义。
- OpDesc=false 表示降序，OpAsc=true 表示升序。
- 多字段排序按字段名字典序确定优先级；最终同值按 _id 升序。
- 混合投影时只保留 true 字段；不存在的字段忽略。

## 更新与删除

Update、Delete 返回匹配数量并原子处理整批文档；更新不能修改 `_id`，每个字段最多使用一个操作符。

```go
n, err := users.Update(ctx, jsondb.Map{"_id": "alice"}, jsondb.Map{
    "age": jsondb.Map{"$inc": 1},          // 缺失字段从 0 开始
    "credits": jsondb.Map{"$dcr": 2},      // 缺失字段从 0 开始
    "active": true,                        // 直接赋值
    "nickname": jsondb.Map{"$set": "Al"},
    "obsolete": jsondb.Map{"$unset": true}, // 删除字段，参数值忽略
    "literal": jsondb.Map{"$set": jsondb.Map{"$inc": 3}},
})
if err != nil {
    return err
}
fmt.Println("updated:", n)

n, err = users.Delete(ctx, jsondb.Map{"active": false})
if err != nil {
    return err
}
fmt.Println("deleted:", n)
```

- $inc / $dcr 的参数和已有字段必须是数值。
- 包含 $ 前缀键的对象值用 $set 包裹，避免被解释成操作符。
- Delete(ctx, nil) 会删除集合内全部文档。

## 索引

每个集合自动建立 `_id` 跳表；不支持复合索引。索引定义落盘、内容驻留内存；事务内扫描 bytes 视图，不使用二级索引。

```go
indexes := []jsondb.Index{
    {Field: "age", Type: jsondb.IndexSkipTable},            // 数字/字符串的相等、in、范围
    {Field: "status", Type: jsondb.IndexHashTable},         // 标量相等、in
    {Field: "score", Type: jsondb.IndexInvertedRoaring},     // 标量相等、in，不索引数组元素
    {Field: "email", Type: jsondb.IndexUnique},             // 完整逻辑值唯一
}
for _, index := range indexes {
    if err := users.CreateIndex(ctx, index.Field, index.Type); err != nil {
        return err
    }
}
registered, err := users.Indexes(ctx)
if err != nil {
    return err
}
fmt.Println(registered) // 不包含内置 _id 索引
if err := users.DropIndex(ctx, "age", jsondb.IndexSkipTable); err != nil {
    return err
}
```

- 同一字段可创建不同类型；重复创建或删除不存在的索引会报错。
- Unique：缺失不参与约束，null 最多一个，对象/数组按完整值比较。
- 创建时检查已有文档；事务提交检查最终状态，事务内可暂时重复。
- 数字/字符串的 Unique 还支持相等、in、范围查询。
- AND 可合并候选集；OR 仅在每个分支都可生成候选集时使用索引。

## 自定义操作符

注册对单个 DB 实例有效，重开后需重新注册。回调参数是隔离副本，可并发调用；注册后查询回退扫描以保留回调错误行为。

```go
err := db.RegisterOperator("$startsWith", func(value any, exists bool, operand any) (bool, error) {
    prefix, ok := operand.(string)
    if !ok {
        return false, fmt.Errorf("$startsWith requires a string")
    }
    text, ok := value.(string)
    return exists && ok && strings.HasPrefix(text, prefix), nil
})
if err != nil {
    return err
}
rows, err := users.Find(ctx, jsondb.Map{
    "name": jsondb.Map{"$startsWith": "Al"},
})
if err != nil {
    return err
}
fmt.Println(rows)
```

- 名称必须以 $ 开头，不能重复或使用保留的内置操作符名。
- 可用于字段条件、$not、$include 和聚合 $match；回调错误直接返回。
- 不要在事务中的回调内调用同一 DB 的读写方法。

## 聚合

管道按顺序执行，首次分组前保留 bytes 快照和 ID 列表，通过 Get 读取源字段；分组后处理逻辑结果 Map。

```mermaid
flowchart LR
    SNAP["不可变 bytes 快照 / ID"] --> STAGES["match / sort / skip / limit"]
    STAGES --> GROUP["Get 分组键 / 累加字段"]
    GROUP --> MAP["分组状态 / 结果 Map"]
    MAP --> NEXT["后续阶段 / 隔离结果"]
```

```go
groups, err := users.Aggregate(ctx, []jsondb.Map{
    {"$match": jsondb.Map{"age": jsondb.Map{"$gte": 18}}},
    {"$group": jsondb.Map{
        "_id": "$team", // nil 表示全部归为一组
        "count": jsondb.Map{"$count": jsondb.Map{}},
        "total": jsondb.Map{"$sum": "$age"},
        "average": jsondb.Map{"$avg": "$age"},
        "min": jsondb.Map{"$min": "$age"},
        "max": jsondb.Map{"$max": "$age"},
    }},
    {"$sort": jsondb.Map{"count": -1}}, // 聚合仅支持单字段排序
    {"$skip": 0},
    {"$limit": 10},                    // 聚合 limit 必须 > 0
})
if err != nil {
    return err
}
fmt.Println(groups)
```

- 也可用 $sum: 1 计数；数值累加器接受 "$字段" 或数值常量。
- 跳过缺失/null，遇到其他非数值报错。
- 没有有效值时 sum 为 0，avg/min/max 为 null；空输入返回空列表。
- 仅支持上述五类阶段与顶层字段引用；空管道返回全部文档。

## 事务

Begin 持有独占锁，结束前只使用 `tx.Collection`；不要并发使用同一 Tx。批量失败不部分生效，提交同步成功后才发布 bytes 和索引。

```mermaid
flowchart LR
    OLD["已提交 bytes"] --> COPY["复制后 Set / Delete"]
    COPY --> STAGED["事务暂存 bytes"]
    STAGED --> CHECK["准备索引值 / 唯一性校验"]
    CHECK --> RECORD["构造逻辑增量记录"]
    RECORD --> SYNC["DiskCodec.Encode / 追加 / Sync"]
    SYNC -->|"成功"| PUBLISH["发布 bytes 和索引 / 解锁"]
    CHECK -->|"失败"| KEEP["丢弃暂存 / 保留旧状态 / 解锁"]
    COPY -->|"失败"| KEEP
    STAGED -->|"回调错误 / 取消"| KEEP
    SYNC -->|"失败"| KEEP
```

```go
err := db.Transaction(ctx, func(tx *jsondb.Tx) error {
    if err := tx.Collection("users").Insert(ctx, jsondb.Map{
        "_id": "dave", "name": "Dave",
    }); err != nil {
        return err
    }
    return tx.Collection("audit").Insert(ctx, jsondb.Map{
        "event": "created dave",
    })
})
if err != nil {
    return err
}

tx, err := db.Begin(ctx)
if err != nil {
    return err
}
defer tx.Rollback() // Commit 成功后本次回滚返回已结束错误，此处忽略
if _, err := tx.Collection("users").Update(ctx,
    jsondb.Map{"_id": "alice"}, jsondb.Map{"active": true},
); err != nil {
    return err
}
if err := tx.Collection("audit").Insert(ctx, jsondb.Map{
    "event": "activated alice",
}); err != nil {
    return err
}
if err := tx.Commit(); err != nil {
    return err
}
```

- 推荐回调形式：由库提交或回滚；回调返回错误即回滚。
- 回调内不能手动 Commit/Rollback，也不能把 Tx 带出回调使用。
- 显式事务：即使 context 已取消，也要 Commit 或 Rollback 释放锁。

## 落盘回放与压实

DiskCodec 编码逻辑记录和快照，不直接保存 MemCodec 的内部 bytes。打开时回放后重建索引；文件大于 32 MiB 且估算失效比例达到阈值时自动压实。

```mermaid
flowchart LR
    FILE["记录：版本 / 长度 / CRC / Codec 名称"] --> VALIDATE{"完整且校验正确？"}
    VALIDATE -->|"尾部不完整"| TRUNCATE["截断到最后完整记录"]
    VALIDATE -->|"完整记录校验失败"| ERROR["Open 返回错误"]
    VALIDATE -->|"是"| DECODE["按名称调用 DiskCodec.Decode"]
    DECODE -->|"未注册或解码失败"| ERROR
    DECODE --> REPLAY["MemCodec.Encode / Set / Delete"]
    REPLAY --> INDEX["通过 Get 重建索引"]
    TRUNCATE --> INDEX
    INDEX -->|"手动 Compact / 写入达到阈值"| SNAPSHOT["逻辑快照"]
    SNAPSHOT --> TEMP["DiskCodec.Encode / 同目录临时文件"]
    TEMP --> SYNC["Sync 文件 / 原子替换 / Sync 目录"]
```

```go
if err := db.Compact(); err != nil {
    return err
}

if err := db.Close(); err != nil {
    return err
}
```

- 手动压实不受 32 MiB 限制，执行期间持有数据库独占锁。
- 关闭错误需要显式检查。
- 日志写入或同步失败后，DB 停止接受写入，需要关闭并重新 Open。
- 此类失败提交重开后可能存在或不存在；回放不会重新执行查询/回调。
- 自动压实失败不撤销已成功提交；替换后同步失败会停止接受写入。
- bytes 长期保存文档；Map 仅用于接口、对象字段、分组及逻辑记录等。
- 快照尺寸按逻辑 JSON 估算，不按自定义内存编码长度计算。
- JSON 快照省略空的 Batch 和 indexes；非空索引与文档 _id 保留。

记录头目前写版本字节 `4`（变量名 `magicV5`），不能仅据版本字节判断文件兼容。持久性依赖文件系统的同步及原子替换语义；切换版本或磁盘编码内容前备份并验证。
