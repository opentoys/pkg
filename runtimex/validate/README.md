# validate

按结构体字段的 `validate` 标签执行校验。`Validate` 和 `Validator.Validate` 接受结构体或非 nil 结构体指针，按字段及规则顺序返回第一个错误；未标记字段不会校验。

```go
import "github.com/opentoys/pkg/runtimex/validate"

type Request struct {
    Name string `validate:"required,min=2,max=40"`
    Age  int    `validate:"gte=18,lt=100;年龄必须小于 100"`
    Role string `validate:"oneof=admin user"`
}

err := validate.Validate(Request{Name: "Ada", Age: 20, Role: "user"})
```

## 内置检查器

规则按标签中从左到右的顺序执行，返回第一个错误。

| 规则 | 说明 | 示例 |
| --- | --- | --- |
| `required` | 字段不能是 Go 零值；非 nil 指针本身不是零值 | `validate:"required"` |
| `omitempty` | 字段是 Go 零值时，跳过该字段后续规则 | `validate:"omitempty,min=3"` |
| `gt=N` | 数字大于 N | `validate:"gt=0"` |
| `gte=N` | 数字大于或等于 N | `validate:"gte=18"` |
| `lt=N` | 数字小于 N | `validate:"lt=100"` |
| `lte=N` | 数字小于或等于 N | `validate:"lte=100"` |
| `min=N` | 数字大于或等于 N；字符串或集合的长度不少于 N | `validate:"min=2"` |
| `max=N` | 数字小于或等于 N；字符串或集合的长度不超过 N | `validate:"max=40"` |
| `oneof=A B` | 字段的字符串表示等于空格分隔的候选值之一 | `validate:"oneof=admin user"` |

`gt`、`gte`、`lt` 和 `lte` 支持数字字段；`min` 和 `max` 还支持字符串、切片、数组及 Map，字符串长度按 Unicode 码点计算。数值条件接受整数或小数，比较时保留精度。`oneof` 支持字符串、布尔值及数字，候选值以空格分隔。

除 `required` 和 `omitempty` 外，内置规则会解引用指针；nil 不通过这些规则。未标记的嵌套结构体不会递归校验。标签为 `validate:"-"` 的字段跳过校验。

规则后使用分号设置该规则失败时的错误消息；消息不能包含逗号。例如 `validate:"required;姓名必填"`。错误可通过 `errors.As` 获取 `*validate.FieldError`，其中包含字段名、规则及参数。

## 自定义检查器

包级 `validate.Register` 将规则注册到全局验证器，之后可通过包级 `validate.Validate` 使用：

```go
err := validate.Register("global_even", func(value any, _ string) error {
    n, ok := value.(int)
    if !ok || n%2 != 0 {
        return errors.New("必须为偶数")
    }
    return nil
})
if err != nil { return err }

type Input struct { Number int `validate:"global_even"` }
err = validate.Validate(Input{Number: 4})
```

全局规则在进程内共享；重复注册同名规则会返回错误。`validate.New()` 创建的验证器使用独立的规则集合，不会自动包含全局自定义规则。无论使用全局还是独立验证器，都应在并发校验开始前完成注册，不要并发注册和校验。

也可以通过 `Validator.Register` 注册规则。函数接收字段原值（包括指针）和 `=` 后的参数，返回 `nil` 表示通过；返回的错误可通过 `errors.Is` 获取。注册应在并发校验开始前完成，内置规则不能覆盖。

不带参数时，使用 `validate:"even"`，回调的 `argument` 是空字符串：

```go
v := validate.New()
err := v.Register("even", func(value any, _ string) error {
    n, ok := value.(int)
    if !ok || n%2 != 0 {
        return errors.New("必须为偶数")
    }
    return nil
})
if err != nil { return err }

type Input struct { Number int `validate:"even"` }
err = v.Validate(Input{Number: 3})
```

带参数时，使用 `validate:"prefix=usr_"`，回调的 `argument` 是 `"usr_"`：

```go
v := validate.New()
err := v.Register("prefix", func(value any, argument string) error {
    if argument == "" {
        return errors.New("prefix 规则需要参数")
    }
    text, ok := value.(string)
    if !ok || !strings.HasPrefix(text, argument) {
        return fmt.Errorf("必须以 %q 开头", argument)
    }
    return nil
})
if err != nil { return err }

type Input struct { UserID string `validate:"prefix=usr_"` }
err = v.Validate(Input{UserID: "usr_123"})
```

示例分别需要导入 `errors`，以及带参数示例中的 `fmt`、`strings`。没有 `=` 和写成 `=` 时，回调收到的 `argument` 都是空字符串；规则可以自行决定是否接受空参数。

结构体字段和标签按 `reflect.Type` 缓存，后续校验会复用解析结果；缓存不保存自定义规则，自定义规则仍属于各自的 `Validator`。缓存会保留已见过的类型，应避免从不可信输入生成无限多种动态结构体类型。
