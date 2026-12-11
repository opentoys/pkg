# csv

```go
package main

import (
    "fmt"
    "strings"

    "github.com/opentoys/pkg/encoding/csv"
)

type User struct {
    Name   string `csv:"name"` // 使用 name 作为列名
    Age    int    `csv:"age"`  // 基础类型按文本转换
    Secret string `csv:"-"`    // 忽略该字段
}

func main() {
    users := []User{{Name: "Alice", Age: 18}}
    data, err := csv.Marshal(users) // 首行写入列名
    if err != nil { panic(err) }
    fmt.Print(string(data))

    var decoded []User
    if err := csv.Unmarshal(data, &decoded); err != nil { panic(err) } // 按列名映射字段

    var builder strings.Builder
    if err := csv.NewEncoder(&builder).Encode(users); err != nil { panic(err) } // 写入 io.Writer
    if err := csv.NewDecoder(strings.NewReader(builder.String())).Decode(&decoded); err != nil { panic(err) } // 读取 io.Reader
}
```

支持结构体、结构体切片和结构体指针切片；解码目标需要传入指针。未标记字段使用 Go 字段名，未导出字段和 `csv:"-"` 字段被忽略。未知列被忽略，重复列名会返回错误。支持字符串、布尔值、整数、浮点数、指针及 `encoding.TextMarshaler` / `encoding.TextUnmarshaler`；空字段解码为 nil 指针。结构体字段元数据按类型缓存，可并发使用。

```go
var output strings.Builder
encoder := csv.NewEncoder(&output)
encoder.SetBOM(true) // 在输出开头写入 UTF-8 BOM，默认关闭
if err := encoder.Encode(users); err != nil { panic(err) }

decoder := csv.NewDecoder(strings.NewReader(output.String()))
decoder.SetBOM(true) // 读取时移除可选的 UTF-8 BOM，默认关闭
if err := decoder.Decode(&decoded); err != nil { panic(err) }
```
