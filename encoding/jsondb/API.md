# JSONDB API 参考

单文件、嵌入式 JSON 文档数据库，仅依赖 Go 标准库。每个数据库文件只能由一个进程或一个 `DB` 实例打开；库不提供文件锁。

## 目录

- [快速开始](#quick-start)
- [公开 API 一览](#api-reference)
- [数据库和集合](#database)
  - [打开、配置和关闭](#open)
  - [存储编码器](#codec)
  - [插入文档](#insert)
  - [查询文档](#find)
  - [更新文档](#update)
  - [删除文档](#delete)
  - [手动压实](#compact)
  - [二级索引](#indexes)
- [查询操作符](#query-operators)
  - [字段投影](#projection)
  - [自定义查询操作符](#custom-operators)
- [更新操作符](#update-operators)
- [聚合](#aggregate)
- [事务](#transactions)
  - [回调事务](#transaction-callback)
  - [显式提交或回滚](#transaction-explicit)

<a id="quick-start"></a>
## 快速开始

导入路径：`github.com/opentoys/pkg/encoding/jsondb`。示例中的 `Map` 和 `Select` 分别是 `map[string]any` 和 `map[string]bool` 的别名。


```go
db, err := jsondb.Open("data.jdb", jsondb.WithCompactionThreshold(0.5))
if err != nil { /* handle error */ }
defer db.Close()

ctx := context.Background()
users := db.Collection("users")
err = users.Insert(ctx, jsondb.Map{"_id": "alice", "age": 20})
n, err := users.Update(ctx,
    jsondb.Map{"age": jsondb.Map{"$gte": 18}},
    jsondb.Map{"age": jsondb.Map{"$inc": 1}, "active": true})

rows, err := users.Find(ctx, jsondb.Map{
    jsondb.OpSort: jsondb.Map{"age": false},
    jsondb.OpSkip: 0, jsondb.OpLimit: 10,
})

groups, err := users.Aggregate(ctx, []jsondb.Map{
    {"$group": jsondb.Map{"_id": "$team", "count": jsondb.Map{"$sum": 1}}},
})

err = db.Transaction(ctx, func(tx *jsondb.Tx) error {
    return tx.Collection("audit").Insert(ctx, jsondb.Map{"event": "updated"})
})
```

以下示例除特别说明外都假设已创建 `ctx`、`db` 和 `users`，并省略部分错误处理。`Insert` 支持多个文档，`Update` 和 `Delete` 返回匹配文档数，默认处理全部匹配项。`_id` 必须是非空字符串，缺省时自动生成；生成的 ID 不会写回传入的 map。新插入文档的顶层字段名不能为空或以 `$` 开头，嵌套对象不受此限制；已有文件仍可读取。输入和返回值都经过 JSON 深拷贝，数字以 `float64` 表示。集合在第一次成功插入时创建。空过滤器匹配所有文档，`Limit: 0` 表示无限制；排序字段相同时以 `_id` 升序排序。

<a id="api-reference"></a>
## 公开 API 一览

以下签名省略包名前缀；所有接收 `ctx` 的操作都要求非 nil 的 context，并会在适当的操作阶段检查取消状态。

```go
type Map = map[string]any
type Select = map[string]bool
type Option func(*DB)
type Operator func(value any, exists bool, operand any) (bool, error)
type Codec interface {
    Marshal(any) ([]byte, error)
    Unmarshal([]byte, any) error
}
type Index struct { Field string; Type string }
type JsonZip struct{}

func Open(path string, opts ...Option) (*DB, error)
func WithCompactionThreshold(v float64) Option
func WithCodec(name string, codec Codec) Option
func WithCodecDecoder(name string, codec Codec) Option
func (db *DB) Collection(name string) *Collection
func (db *DB) Close() error
func (db *DB) Compact() error
func (db *DB) RegisterOperator(name string, fn Operator) error
func (db *DB) Begin(ctx context.Context) (*Tx, error)
func (db *DB) Transaction(ctx context.Context, fn func(*Tx) error) error
func (tx *Tx) Collection(name string) *Collection
func (tx *Tx) Commit() error
func (tx *Tx) Rollback() error
func (c *Collection) Insert(ctx context.Context, docs ...Map) error
func (c *Collection) Find(ctx context.Context, filter Map) ([]Map, error)
func (c *Collection) Update(ctx context.Context, filter, update Map) (int, error)
func (c *Collection) Delete(ctx context.Context, filter Map) (int, error)
func (c *Collection) Aggregate(ctx context.Context, pipeline []Map) ([]Map, error)
func (c *Collection) CreateIndex(ctx context.Context, field, indexType string) error
func (c *Collection) DropIndex(ctx context.Context, field, indexType string) error
func (c *Collection) Indexes(ctx context.Context) ([]Index, error)
```

`Id` 的值为 `"_id"`。索引类型常量包括 `IndexHashTable`、`IndexSkipTable`、`IndexUnique`、`IndexInvertedRoaring`；查询、更新和聚合操作符均提供相应的 `Op` 前缀常量，例如 `OpGte`、`OpInc`、`OpGroup`。`JsonZip` 还公开实现 `Marshal` 和 `Unmarshal`。

<a id="database"></a>
## 数据库和集合

<a id="open"></a>
### 打开、配置和关闭

```go
ctx := context.Background()
db, err := jsondb.Open("data.jdb", jsondb.WithCompactionThreshold(0.5))
if err != nil {
    return err
}
defer db.Close()

users := db.Collection("users")
```

`WithCompactionThreshold` 可省略，默认值为 `0.5`，有效范围为 `(0, 1)`。自动压实只在文件大于 32 MiB 且估算的失效记录比例达到阈值时触发。`Collection` 获取集合句柄，首次成功插入时才创建集合；`Close` 关闭数据库文件。关闭错误可通过显式调用 `err := db.Close()` 检查。

<a id="codec"></a>
### 自定义存储编码器

默认使用 JSON。可以实现 `Codec` 接口，并在打开数据库时注册和选用：

```go
type Codec interface {
    Marshal(any) ([]byte, error)
    Unmarshal([]byte, any) error
}

db, err := jsondb.Open("data.jdb", jsondb.WithCodec("my-codec-v1", codec))
```

名称会写入每条记录，重开时必须通过 `WithCodec` 或 `WithCodecDecoder` 注册相同名称的解码器；未注册时打开失败，不会将该记录当成损坏尾部截断。`WithCodecDecoder` 只注册读取能力，不改变新写入的编码方式，可用于切换编码器时读取旧记录。压实快照使用当前选中的编码器；未选择编码器时使用 JSON。名称 `json` 保留，名称须为 1–255 字节，重复名称和 nil 编码器无效。

内置 `jsondb.JsonZip{}` 实现 `Codec`：JSON 编码不超过 8 KiB 时保存未压缩数据，超过时使用 gzip。例如：

```go
db, err := jsondb.Open("data.jdb", jsondb.WithCodec("jsonzip", jsondb.JsonZip{}))
// 使用该文件时，后续 Open 也要注册名称为 jsonzip 的解码器。
```

编码器需要正确往返库传入的记录结构，并保留文档的 JSON 数据模型：对象为 `map[string]any`、数组为 `[]any`、数字为 `float64`，其他值为字符串、布尔值或 `nil`。解码返回其他文档值类型会使打开失败。使用 gob 时，接口值中的 `map[string]any` 和 `[]any` 等具体类型需要事先注册。自定义编码器的压实比例仍按 JSON 快照大小估算，因此只是近似值。

<a id="insert"></a>
### 插入文档

```go
err := users.Insert(ctx,
    jsondb.Map{"_id": "alice", "name": "Alice", "age": 20},
    jsondb.Map{"_id": "bob", "name": "Bob", "age": 25},
)
if err != nil {
    return err
}
```

`Insert` 接受一个或多个文档，同一批次原子提交。`_id` 必须是非空字符串，缺省时自动生成，不会写回传入的 map；主键冲突会使整个批次失败。

<a id="find"></a>
### 查询文档

```go
rows, err := users.Find(ctx, jsondb.Map{"age": jsondb.Map{jsondb.OpGte: 18}})
if err != nil {
    return err
}
for _, row := range rows {
    fmt.Println(row)
}
```

OpSelect 控制字段投影；传入 `nil` 返回全部字段。结果为 JSON 深拷贝，修改结果不会修改数据库。

<a id="update"></a>
### 更新文档

```go
count, err := users.Update(ctx, jsondb.Map{"_id": "alice"}, jsondb.Map{
    "age": jsondb.Map{jsondb.OpInc: 1},
    "active": true,
})
if err != nil {
    return err
}
fmt.Println("updated:", count)
```

`Update` 对所有匹配文档执行更新，返回匹配数量；批量更新原子提交。

<a id="delete"></a>
### 删除文档

```go
count, err := users.Delete(ctx, jsondb.Map{"active": false})
if err != nil {
    return err
}
fmt.Println("deleted:", count)
```

`Delete` 删除所有匹配文档并返回数量；空过滤器会匹配集合内所有文档，批量删除原子提交。

<a id="compact"></a>
### 手动压实

```go
if err := db.Compact(); err != nil {
    return err
}
```

`Compact` 将当前状态写入新文件并替换旧日志；压实期间会阻塞数据库操作。

<a id="indexes"></a>
### 二级索引

```go
err := users.CreateIndex(ctx, "age", jsondb.IndexSkipTable)
err = users.CreateIndex(ctx, "email", jsondb.IndexUnique)
indexes, err := users.Indexes(ctx)
err = users.DropIndex(ctx, "age", jsondb.IndexSkipTable)
```

索引只针对单个顶层字段，同一字段可创建不同类型；重复创建或删除不存在的索引返回错误。事务集合句柄不支持索引管理。哈希表和 Roaring 倒排索引加速标量的相等与 `$in`；跳表加速数字、字符串的相等、`$in` 和范围比较。每个集合自动建立 `_id` 跳表，支持相等、`$in` 和范围查询；该内置索引不在 `Indexes` 返回的用户索引定义中，也不能删除。多字段和 `$and` 可合并候选集；`$or` 的每个分支都能生成候选集时才使用索引。其余条件回退扫描，候选结果仍由匹配器验证。注册自定义操作符后查询会回退扫描，以保留回调的错误行为。

索引定义保存在数据库日志中，索引内容驻留内存并在打开时重建，增加内存使用及打开、写入开销。插入、更新、删除及事务提交只维护受影响的索引项；事务内查询扫描事务视图，不使用二级索引。不同版本之间的文件兼容性应先通过备份验证；压实会保留索引定义。

`IndexUnique` 使用跳表保证同一集合中该字段的完整 JSON 值唯一，也可加速数字和字符串的相等、`$in` 和范围查询。缺失字段不参与约束；`null` 是一个值，最多出现一次。创建时检查已有文档，提交时检查事务的最终状态，冲突会使创建或提交失败；事务内可以暂时出现重复值。数组和对象按完整值比较，对象键顺序不影响比较。

<a id="query-operators"></a>
## 查询操作符

以下示例使用 `jsondb.Map`（下表简写为 `Map`），适用于 `Find`、`Update`、`Delete` 的过滤参数以及聚合管道的 `$match`。同一个过滤对象内的条件同时生效；字段可以直接赋值表示相等，例如 `Map{"status": "active"}`。

| 操作符     | 含义                                       | 简单示例                                                         |
| ---------- | ------------------------------------------ | ---------------------------------------------------------------- |
| `$eq`      | 字段存在且等于指定值                       | `Map{"age": Map{"$eq": 18}}`                                     |
| `$ne`      | 字段不存在或不等于指定值                   | `Map{"status": Map{"$ne": "disabled"}}`                          |
| `$gt`      | 字段大于指定值                             | `Map{"age": Map{"$gt": 18}}`                                     |
| `$gte`     | 字段大于或等于指定值                       | `Map{"age": Map{"$gte": 18}}`                                    |
| `$lt`      | 字段小于指定值                             | `Map{"age": Map{"$lt": 65}}`                                     |
| `$lte`     | 字段小于或等于指定值                       | `Map{"age": Map{"$lte": 65}}`                                    |
| `$in`      | 字段存在且等于数组中的任一完整值           | `Map{"status": Map{"$in": []any{"active", "pending"}}}`          |
| `$nin`     | 字段不存在，或不等于数组中的任何完整值     | `Map{"status": Map{"$nin": []any{"disabled", "pending"}}}`       |
| `$and`     | 数组中的条件全部满足                       | `Map{"$and": []Map{{"age": Map{"$gte": 18}}, {"active": true}}}` |
| `$or`      | 数组中的至少一个条件满足                   | `Map{"$or": []Map{{"role": "admin"}, {"active": true}}}`         |
| `$nor`     | 数组中的条件均不满足                       | `Map{"$nor": []Map{{"role": "admin"}, {"active": true}}}`        |
| `$not`     | 字段条件不满足                             | `Map{"age": Map{"$not": Map{"$gte": 18}}}`                       |
| `$regex`   | 字符串匹配 Go 正则表达式                   | `Map{"name": Map{"$regex": "^A"}}`                               |
| `$type`    | 字段的 JSON 类型匹配                       | `Map{"name": Map{"$type": "string"}}`                            |
| `$size`    | 数组长度等于指定值或满足比较条件           | `Map{"tags": Map{"$size": Map{"$gt": 2}}}`                       |
| `$include` | 数组至少有一个元素等于指定值或满足字段条件 | `Map{"tags": Map{"$include": Map{"$regex": "^go"}}}`             |

`$and`、`$or` 和 `$nor` 需要非空条件数组；同一字段可组合多个比较条件，例如 `Map{"age": Map{"$gte": 18, "$lt": 65}}`。大小比较只支持同类型的数字或字符串，其他类型不匹配。`$in` 和 `$nin` 按完整值比较，不会遍历文档中的数组。`$type` 支持 `string`、`number`（或 `double`）、`bool`（或 `boolean`）、`object`、`array` 和 `null`。字段名仅匹配顶层字段，不解析点号路径。`Map{"field": Map{OpExists: true}}` 匹配字段存在（包括 null），false 匹配字段缺失；参数必须是布尔值。

`$size` 接受非负整数（如 `Map{"$size": 2}`），也接受 `$eq`、`$ne`、`$gt`、`$gte`、`$lt`、`$lte` 组合条件。`$include` 可直接指定元素（如 `Map{"$include": "go"}`），也可指定元素条件。字段不存在或不是数组时均不匹配。

`Find` 的同一个 `Map` 可包含 `$sort`、`$skip` 和 `$limit`；这些选项只适用于 `Find`。`$sort` 接受字段到方向的对象：`true` 或 `1` 为升序，`false` 或 `-1` 为降序；多个字段按字段名字典序确定优先级。`OpAsc=true` 为升序，`OpDesc=false` 为降序。`$skip` 和 `$limit` 为非负整数，`$limit: 0` 表示不限制。例如：

```go
rows, err := users.Find(ctx, jsondb.Map{
    "age": jsondb.Map{jsondb.OpGte: 18},
    jsondb.OpSort: jsondb.Map{"age": false},
    jsondb.OpSkip: 5, jsondb.OpLimit: 10,
    jsondb.OpSelect: jsondb.Select{"name": true, "age": true},
})
```

<a id="projection"></a>
### 字段投影

在 `Find` 的过滤条件 Map 中使用 `OpSelect` 设置投影，值支持 `Select` 或布尔值组成的普通 Map；其他类型返回错误。传入 `nil` 或空 map 返回全部字段。有任意 `true` 时，仅返回标为 `true` 的字段；全部为 `false` 时返回其他所有字段。混用时，未指定字段也被隐藏，`false` 字段明确隐藏；`_id` 与其他字段遵循相同规则。不存在的字段会被忽略。投影在筛选、排序和分页之后执行。

```go
// 只返回 name 和 age（不自动包含 _id）
rows, err := users.Find(ctx, jsondb.Map{jsondb.OpSelect: jsondb.Select{"name": true, "age": true}})
// 返回除 password 外的所有字段
rows, err = users.Find(ctx, jsondb.Map{jsondb.OpSelect: jsondb.Select{"password": false}})
```

<a id="custom-operators"></a>
### 自定义查询操作符

可以为单个数据库实例注册字段查询操作符：

```go
err := db.RegisterOperator("$startsWith", func(value any, exists bool, operand any) (bool, error) {
    prefix, ok := operand.(string)
    if !ok { return false, fmt.Errorf("$startsWith requires a string") }
    text, ok := value.(string)
    return exists && ok && strings.HasPrefix(text, prefix), nil
})
rows, err := users.Find(ctx, jsondb.Map{"name": jsondb.Map{"$startsWith": "Al"}})
```

示例需要导入 `fmt` 和 `strings`。名称必须以 `$` 开头且不能是已注册或保留的内置操作符；注册只在当前 `DB` 实例有效，重开后需重新注册。操作符用于字段条件，也支持 `$not`、`$include` 和聚合 `$match`。`exists` 区分字段缺失和字段值为 `null`；值和参数是 JSON 副本，数字为 `float64`。回调错误会使查询或写操作失败；空结果不会调用回调，因此回调只在实际处理文档时验证参数。回调可能并发执行，须自行保证线程安全；事务持有数据库锁，不要在回调中调用同一数据库的读写操作。

<a id="update-operators"></a>
## 更新操作符

更新对象按字段指定，普通值直接赋值，例如 `Map{"active": true}`。以下示例为 `Update` 的第三个参数：

| 操作符   | 含义                                         | 简单示例                               |
| -------- | -------------------------------------------- | -------------------------------------- |
| `$set`   | 显式设置字段值                               | `Map{"active": Map{"$set": true}}`     |
| `$unset` | 删除字段，操作符的值被忽略                   | `Map{"obsolete": Map{"$unset": true}}` |
| `$inc`   | 给数值字段增加指定数值；字段不存在时从零开始 | `Map{"age": Map{"$inc": 1}}`           |
| `$dcr`   | 给数值字段减去指定数值；字段不存在时从零开始 | `Map{"age": Map{"$dcr": 1}}`           |

可组合不同字段的操作，例如：

```go
n, err := users.Update(ctx, jsondb.Map{"_id": "alice"}, jsondb.Map{
    "age":    jsondb.Map{"$inc": 1},
    "active": true,
})
```

`$inc` 和 `$dcr` 的参数和已有字段必须是数值；`_id` 不能修改。每个字段最多使用一个操作符。如果要设置的对象本身包含以 `$` 开头的键，使用 `$set` 显式包裹，例如 `Map{"data": Map{"$set": Map{"$inc": 1}}}`。不支持的操作符返回错误。

<a id="aggregate"></a>
## 聚合

`Aggregate` 接受按顺序执行的管道，语法参考 [MongoDB 聚合管道](https://www.mongodb.com/docs/manual/reference/operator/aggregation/group/)。例如先筛选成年用户，再按团队统计，并按人数降序排列：

```go
groups, err := users.Aggregate(ctx, []jsondb.Map{
    {"$match": jsondb.Map{"age": jsondb.Map{"$gte": 18}}},
    {"$group": jsondb.Map{
        "_id":     "$team",
        "count":   jsondb.Map{"$sum": 1},
        "total":   jsondb.Map{"$sum": "$age"},
        "average": jsondb.Map{"$avg": "$age"},
        "min":     jsondb.Map{"$min": "$age"},
        "max":     jsondb.Map{"$max": "$age"},
    }},
    {"$sort": jsondb.Map{"count": -1}},
    {"$skip": 0},
    {"$limit": 10},
})
```

| 管道阶段 | 用途                                                                           |
| -------- | ------------------------------------------------------------------------------ |
| `$match` | 使用查询过滤条件筛选当前结果。                                                 |
| `$group` | 按 `_id` 分组，并计算各输出字段。`_id` 为 `"$字段名"` 或 `nil`（全部归一组）。 |
| `$sort`  | 按一个字段排序，`1` 升序、`-1` 降序。                                          |
| `$skip`  | 跳过指定数量的结果，允许 0。                                                   |
| `$limit` | 最多返回指定数量的结果，必须大于 0。                                           |

`$group` 支持 `$sum`、`$avg`、`$min`、`$max` 和 `$count` 累加器。`$sum: 1` 或 `$count: {}` 统计组内文档数；其他累加器接受 `"$字段名"` 或数值常量。`$sum` 和 `$avg` 跳过缺失或 `null` 的值；当前实现的所有数值累加器遇到非数值会返回错误。没有有效值时 `$sum` 为 0，`$avg`、`$min`、`$max` 为 `null`。没有匹配文档时返回空列表。

此实现仅支持上述阶段、顶层字段引用和单字段排序；不支持其他 MongoDB 表达式或阶段，遇到不支持的操作符会返回错误。空管道返回集合中的全部文档。

<a id="transactions"></a>
## 事务

<a id="transaction-callback"></a>
### 回调事务

```go
err := db.Transaction(ctx, func(tx *jsondb.Tx) error {
    if err := tx.Collection("users").Insert(ctx, jsondb.Map{"_id": "carol"}); err != nil {
        return err
    }
    return tx.Collection("audit").Insert(ctx, jsondb.Map{"event": "created carol"})
})
if err != nil {
    return err
}
```

`Transaction` 将跨集合操作作为一次提交；回调返回错误时回滚。`tx.Collection` 返回事务内集合句柄。

<a id="transaction-explicit"></a>
### 显式提交或回滚

```go
tx, err := db.Begin(ctx)
if err != nil { return err }
defer tx.Rollback() // 提交成功后会返回事务已结束的错误，此处忽略
if err := tx.Collection("audit").Insert(ctx, jsondb.Map{"event": "updated"}); err != nil {
    return err
}
if err := tx.Collection("users").Insert(ctx, jsondb.Map{"_id": "bob"}); err != nil {
    return err
}
return tx.Commit()
```

`Begin` 持有数据库独占锁，直到调用 `Commit` 或 `Rollback`，即使 context 已取消也必须结束事务；因此推荐在 `Begin` 成功后立即 `defer tx.Rollback()`。提交前 context 取消会回滚并释放锁；提交或回滚后再次结束事务会返回错误。事务期间只使用 `tx.Collection`，同一 `DB` 的其他操作会等待事务结束。不要并发使用同一个事务对象。`Transaction` 回调由库负责提交或回滚，不能在回调中手动调用 `Commit` 或 `Rollback`；回调返回错误或提交前 context 取消会回滚，事务对象不能在回调外使用。批量操作失败不会部分生效。

每次提交将一个事务的增量操作作为一条带版本、长度和校验和的记录追加并同步，然后发布内存状态。插入记录新文档，更新记录实际命中的 `_id` 和字段变更，删除记录集合和 `_id`；重放时不重新执行查询条件或自定义操作符。重开时顺序验证记录，末尾不完整记录会被截断，完整记录校验失败会返回错误。文件大于 32 MiB 且估算的失效记录字节占比达到阈值（默认 0.5）时自动压实，也可不受大小限制地调用 `Compact`；压实将当前状态写成完整快照。压实会阻塞写入，使用同目录临时文件、同步及原子替换，并同步目录。自动压实失败不会撤销已经成功的提交；替换后的同步失败会使数据库停止接受写入。日志写入或同步失败后同样必须关闭并重开；失败的提交在重开后可能存在或不存在。

不支持复合索引或多进程并发访问。异常断电后的持久性依赖操作系统和文件系统正确实现同步与原子替换。

当前实现将记录头的版本字节写为 `4`（代码中的标识名为 `recordMagic`）；记录包含编码器名称、长度和校验和。不能仅凭版本字节判断其他版本文件与当前编码格式兼容，打开不兼容文件可能失败。切换版本前请备份并验证数据。
