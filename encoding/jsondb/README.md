# jsondb

单文件嵌入式 JSON 文档数据库，仅依赖 Go 标准库。文档和索引驻留内存；每个文件限一个进程、一个 DB 实例打开，不提供文件锁。

[快速开始](#快速开始) · [配置与编码器](#配置与编码器) · [文档操作](#文档操作) · [查询](#查询) · [索引](#索引) · [聚合](#聚合) · [事务](#事务) · [存储与恢复](#存储与恢复)

## 快速开始

完整程序；在空目录运行。后续片段放入返回 error 的函数，沿用 ctx、db、users，按需导入 context、fmt、strings 和 jsondb。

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

func run() (err error) {
    db, err := jsondb.Open("data.jdb")
    if err != nil {
        return err
    }
    defer func() {
        if closeErr := db.Close(); err == nil {
            err = closeErr
        }
    }()
    ctx := context.Background()
    users := db.Collection("users")
    if err := users.Insert(ctx,
        jsondb.Map{"_id": "alice", "name": "Alice", "age": 20, "team": "go"},
        jsondb.Map{"_id": "bob", "name": "Bob", "age": 25, "team": "go"},
    ); err != nil {
        return err
    }
    rows, err := users.Find(ctx, jsondb.Map{
        "age": jsondb.Map{jsondb.OpGte: 18},
        jsondb.OpSort: jsondb.Map{"age": jsondb.OpDesc},
        jsondb.OpSelect: jsondb.Select{"name": true, "age": true},
        jsondb.OpLimit: 10,
    })
    if err != nil {
        return err
    }
    fmt.Println(rows)
    return nil
}
```

## 配置与编码器

默认 JSON；压实阈值默认 0.5，必须为有限数且位于 (0,1)。nil Option 返回错误。所有 ctx 参数必须非 nil。

```go
// JsonZip：不超过 8 KiB 的 JSON 加未压缩标记保存，更大的 JSON 使用 gzip。
// 该片段独立打开另一个数据库文件。
archive, err := jsondb.Open("archive.jdb",
    jsondb.WithCompactionThreshold(0.8),
    jsondb.WithCodec("jsonzip", jsondb.JsonZip{}),
)
if err != nil {
    return err
}
if err := archive.Collection("events").Insert(ctx,
    jsondb.Map{"event": "created"},
); err != nil {
    archive.Close()
    return err
}
if err := archive.Close(); err != nil {
    return err
}

// 读取旧 jsonzip 记录，新记录改用默认 JSON。
archive, err = jsondb.Open("archive.jdb",
    jsondb.WithCodecDecoder("jsonzip", jsondb.JsonZip{}),
)
if err != nil {
    return err
}
if err := archive.Compact(); err != nil {
    archive.Close()
    return err
}
return archive.Close()
```

自定义编码器实现以下接口。名称写入记录，重开时必须注册；名称非空、最长 255 字节，json 保留且名称不能重复，nil 和带类型的 nil 编码器无效。改变编码内容时使用新名称。

```go
// 顶层声明示例；需要导入 encoding/json。
type customCodec struct{}

func (customCodec) Marshal(v any) ([]byte, error) {
    return json.Marshal(v)
}

func (customCodec) Unmarshal(data []byte, v any) error {
    return json.Unmarshal(data, v)
}

var _ jsondb.Codec = customCodec{}

func openCustom(path string) (*jsondb.DB, error) {
    return jsondb.Open(path, jsondb.WithCodec("custom-v1", customCodec{}))
}
```

Codec 只处理落盘记录和快照，内存仍是 Map。它须往返完整记录，保留 float64、map[string]any、[]any、string、bool、nil；gob 需注册接口中的具体类型。压实比例按 JSON 大小估算。

```mermaid
flowchart LR
    DOC["内存 Map 文档和索引"] --> OP["逻辑增量 / 完整快照"]
    OP --> CODEC["默认 JSON / 自定义 Codec"]
    CODEC --> FILE["版本 4 / 长度 / 校验和 / 编码器名称 / 内容"]
    FILE --> DECODE["按名称解码并重放"]
    DECODE --> DOC
```

## 文档操作

Map 是 map[string]any，Select 是 map[string]bool。输入、结果均经 JSON 深拷贝，数字为 float64。新文档的顶层字段名不能为空或以 $ 开头；嵌套对象不受此限，点号是字面字符。已有文件仍可读取。

```go
// _id 缺省时生成；不会回写输入 Map；显式值必须为非空字符串。
doc := jsondb.Map{"name": "Carol", "age": 30}
if err := users.Insert(ctx, doc); err != nil {
    return err
}
fmt.Println(doc["_id"]) // nil

// 同批插入原子提交；任何主键或唯一索引冲突使整批失败。
if err := users.Insert(ctx,
    jsondb.Map{"_id": "dave", "age": 18},
    jsondb.Map{"_id": "erin", "age": 19},
); err != nil {
    return err
}

// 普通赋值与操作符都按顶层字段指定；_id 禁止修改。
n, err := users.Update(ctx, jsondb.Map{"_id": "alice"}, jsondb.Map{
    "age": jsondb.Map{jsondb.OpInc: 1}, // 缺失时从 0 开始
    "credits": jsondb.Map{jsondb.OpDcr: 2},
    "active": true,
    "obsolete": jsondb.Map{jsondb.OpUnset: true}, // 参数值被忽略
    "settings": jsondb.Map{jsondb.OpSet: jsondb.Map{"$flag": true}},
})
if err != nil {
    return err
}
fmt.Println("matched:", n)

// Update、Delete 默认处理全部匹配项，分别批量原子提交。
// 空过滤器匹配所有文档；空更新对象返回错误。
n, err = users.Delete(ctx, jsondb.Map{"active": false})
if err != nil {
    return err
}
fmt.Println("deleted:", n)
```

## 查询

同一对象内条件取 AND；大小比较仅支持同类型数字或字符串。$in/$nin 比较完整值，不自动遍历数组。未知操作符及非法参数返回错误。

```go
filters := []jsondb.Map{
    {"age": 20},
    {"age": jsondb.Map{jsondb.OpEq: 20}},
    {"status": jsondb.Map{jsondb.OpNe: "disabled"}}, // 包含字段缺失
    {"age": jsondb.Map{jsondb.OpGt: 18, jsondb.OpLte: 65}},
    {"age": jsondb.Map{jsondb.OpGte: 18, jsondb.OpLt: 65}},
    {"status": jsondb.Map{jsondb.OpIn: []any{"active", "pending"}}},
    {"status": jsondb.Map{jsondb.OpNin: []any{"disabled"}}}, // 包含缺失
    {"name": jsondb.Map{jsondb.OpRegex: "^A"}}, // Go 正则表达式
    {"name": jsondb.Map{jsondb.OpType: "string"}},
    {"email": jsondb.Map{jsondb.OpExists: true}}, // 包含 null
    {"email": jsondb.Map{jsondb.OpExists: false}}, // 仅字段缺失
    {"tags": jsondb.Map{jsondb.OpSize: 2}},
    {"tags": jsondb.Map{jsondb.OpSize: jsondb.Map{jsondb.OpGt: 2}}},
    {"tags": jsondb.Map{jsondb.OpInclude: "go"}},
    {"tags": jsondb.Map{jsondb.OpInclude: jsondb.Map{jsondb.OpRegex: "^go"}}},
    {"age": jsondb.Map{jsondb.OpNot: jsondb.Map{jsondb.OpGte: 18}}},
    {jsondb.OpAnd: []jsondb.Map{{"active": true}, {"team": "go"}}},
    {jsondb.OpOr: []jsondb.Map{{"role": "admin"}, {"active": true}}},
    {jsondb.OpNor: []jsondb.Map{{"role": "admin"}, {"active": true}}},
}
for _, filter := range filters {
    rows, err := users.Find(ctx, filter)
    if err != nil {
        return err
    }
    fmt.Println(rows)
}
```

$type 支持 null、string、number/double、bool/boolean、object、array；缺失字段不匹配。逻辑数组必须非空；$size 接受非负整数或大小比较组合；$include 仅匹配数组元素。过滤条件也适用于 Update、Delete 和聚合 $match。

### 排序分页与投影

这些选项仅用于 Find。多排序字段按字段名字典序确定优先级，同值按 _id 升序。投影在筛选、排序和分页之后执行，_id 没有隐式保留规则。

```go
rows, err := users.Find(ctx, jsondb.Map{
    "active": true,
    jsondb.OpSort: jsondb.Map{"age": jsondb.OpDesc}, // false 或 -1 降序
    jsondb.OpSkip: 0,
    jsondb.OpLimit: 10, // 非负整数；0 表示无限制
    jsondb.OpSelect: jsondb.Select{"name": true, "age": true},
})
if err != nil {
    return err
}
fmt.Println(rows)

// OpAsc=true 或 1 升序；全 false 表示排除，其他字段保留。
rows, err = users.Find(ctx, jsondb.Map{
    jsondb.OpSort: jsondb.Map{"age": jsondb.OpAsc},
    jsondb.OpSelect: jsondb.Map{"password": false},
})
if err != nil {
    return err
}
fmt.Println(rows)

// 任意 true 表示包含模式；混合配置只保留 true 字段。
// nil 或空 Select 返回全部字段；不存在字段忽略。
// Select、普通 Map 均可；非对象或非布尔字段值返回错误。
rows, err = users.Find(ctx, jsondb.Map{
    jsondb.OpSelect: jsondb.Select{"name": true, "password": false},
})
if err != nil {
    return err
}
fmt.Println(rows)
```

### 自定义操作符

注册限当前 DB，重开需重新注册；名称以 $ 开头，不得重复或使用内置名称。参数是隔离副本；回调可并发执行，须保证线程安全，且不要在回调中操作同一个数据库。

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

回调仅在处理实际文档时运行，错误会终止查询或写入；空集合不验证回调参数。也支持 $not、$include 和 $match。注册自定义操作符后查询回退扫描，保留回调错误行为。

## 索引

单个顶层字段可建多种索引。内置 _id 跳表不在 Indexes 中列出且不能删除；事务句柄不支持索引管理。索引定义落盘，内容驻留内存，打开时重建，写入时增量维护。

```go
for _, index := range []jsondb.Index{
    {Field: "email", Type: jsondb.IndexHashTable},
    {Field: "age", Type: jsondb.IndexSkipTable},
    {Field: "team", Type: jsondb.IndexInvertedRoaring},
    {Field: "username", Type: jsondb.IndexUnique},
} {
    if err := users.CreateIndex(ctx, index.Field, index.Type); err != nil {
        return err
    }
}
indexes, err := users.Indexes(ctx)
if err != nil {
    return err
}
fmt.Println(indexes)
if err := users.DropIndex(ctx, "age", jsondb.IndexSkipTable); err != nil {
    return err
}
```

Unique 按完整 JSON 值约束：缺失不参与，null 最多一个，对象键顺序无关。创建检查已有数据，事务提交检查最终状态。重复建索引、删除不存在索引返回错误。

```mermaid
flowchart TD
    Q["查询条件"] --> MODE{"事务视图或有自定义操作符？"}
    MODE -->|"是"| SCAN["扫描"]
    MODE -->|"否"| IDX{"可用索引？"}
    IDX -->|"hash / roaring"| EQ["标量相等 / in 候选"]
    IDX -->|"skip / unique"| RANGE["数字或字符串相等 / in / 范围候选"]
    IDX -->|"无"| SCAN
    EQ --> MATCH["匹配器再次验证"]
    RANGE --> MATCH
    SCAN --> MATCH
    MATCH --> RESULT["排序 / 分页 / 投影 / 结果副本"]
```

多字段及 $and 可交集候选；$or 仅在各分支都有候选集时用索引。不支持复合索引。

## 聚合

阶段按顺序执行；空管道返回全部文档。$sort 仅一个字段且方向为 1/-1；$skip 允许 0，$limit 必须大于 0，与 Find 不同。

```go
groups, err := users.Aggregate(ctx, []jsondb.Map{
    {jsondb.OpMatch: jsondb.Map{"age": jsondb.Map{jsondb.OpGte: 18}}},
    {jsondb.OpGroup: jsondb.Map{
        "_id": "$team", // nil 表示全部归为一组
        "count": jsondb.Map{jsondb.OpCount: jsondb.Map{}},
        "total": jsondb.Map{jsondb.OpSum: "$age"},
        "average": jsondb.Map{jsondb.OpAvg: "$age"},
        "min": jsondb.Map{jsondb.OpMin: "$age"},
        "max": jsondb.Map{jsondb.OpMax: "$age"},
    }},
    {jsondb.OpSort: jsondb.Map{"count": -1}},
    {jsondb.OpSkip: 0},
    {jsondb.OpLimit: 10},
})
if err != nil {
    return err
}
fmt.Println(groups)

// $sum: 1 也能计数；其他数值累加器接受字段引用或数值常量。
counts, err := users.Aggregate(ctx, []jsondb.Map{
    {jsondb.OpGroup: jsondb.Map{
        "_id": nil,
        "count": jsondb.Map{jsondb.OpSum: 1},
    }},
})
if err != nil {
    return err
}
fmt.Println(counts)
```

累加器跳过缺失/null，遇到其他非数值报错；无有效值时 sum 为 0，avg/min/max 为 null。无匹配文档返回空列表。仅支持上述阶段和顶层字段引用，不支持其他 MongoDB 表达式。

```mermaid
flowchart LR
    SOURCE["集合快照"] --> FILTER["match 筛选"]
    FILTER --> GROUP["group 分组及累加"]
    GROUP --> SORT["sort 排序"]
    SORT --> PAGE["skip / limit"]
    PAGE --> OUT["结果 Map"]
```

## 事务

回调事务跨集合原子提交，错误或 panic 回滚；生命周期由库管理，回调中不能手动 Commit/Rollback，事务对象不能逃逸或并发使用。

```go
err := db.Transaction(ctx, func(tx *jsondb.Tx) error {
    if err := tx.Collection("users").Insert(ctx,
        jsondb.Map{"_id": "carol", "age": 30},
    ); err != nil {
        return err
    }
    return tx.Collection("audit").Insert(ctx,
        jsondb.Map{"event": "created carol"},
    )
})
if err != nil {
    return err
}
```

Begin 持有数据库独占锁至结束；context 取消也必须释放事务。事务期间仅用 tx.Collection，同 DB 其他操作会等待；提交/回滚后再次结束事务返回错误。

```go
tx, err := db.Begin(ctx)
if err != nil {
    return err
}
defer tx.Rollback() // 成功提交后返回的“事务已结束”错误在此忽略。
if _, err := tx.Collection("users").Update(ctx,
    jsondb.Map{"_id": "alice"},
    jsondb.Map{"age": jsondb.Map{jsondb.OpInc: 1}},
); err != nil {
    return err
}
if err := tx.Collection("audit").Insert(ctx,
    jsondb.Map{"event": "updated alice"},
); err != nil {
    return err
}
return tx.Commit()
```

```mermaid
flowchart TD
    BEGIN["Begin 独占锁"] --> STAGE["事务暂存 / 批量校验"]
    STAGE --> CHECK{"context / 唯一约束有效？"}
    CHECK -->|"否"| ROLLBACK["丢弃暂存并解锁"]
    CHECK -->|"是"| WRITE["追加增量记录并 Sync"]
    WRITE -->|"成功"| PUBLISH["发布文档和索引 / 解锁"]
    WRITE -->|"失败"| FAIL["不发布内存 / 解锁 / 关闭重开"]
```

## 存储与恢复

自动压实条件为文件大于 32 MiB 且估算失效字节占比达到阈值；手动压实不受大小限制。压实持有独占锁，用同目录临时文件、Sync、原子替换和目录同步。

```go
if err := db.Compact(); err != nil {
    return err
}
```

```mermaid
flowchart TD
    OPEN["Open 顺序读取记录"] --> VALID{"版本 / 长度 / 校验 / 编码器"}
    VALID -->|"完整且有效"| REPLAY["快照替换 / 增量按 ID 重放"]
    REPLAY --> INDEX["重建索引"]
    VALID -->|"尾部不完整"| TRUNCATE["截断不完整尾部"]
    TRUNCATE --> INDEX
    VALID -->|"损坏 / 不支持版本 / 编码器未注册"| ERROR["返回错误"]
    INDEX --> READY["数据库就绪"]
```

记录版本字节为 4；同版本字节不保证历史格式兼容，无自动迁移。重放不再执行查询或回调。切换版本前备份并验证。

日志写入/同步失败后须关闭重开，失败提交可能存在也可能不存在。自动压实失败不撤销已提交写入；替换后同步失败会停止接受写入。断电持久性取决于文件系统正确支持同步与原子替换。
