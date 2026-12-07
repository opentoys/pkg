# digital

`digital` 将数字转换为中文大写数字或财务金额格式。

```go
import "github.com/opentoys/pkg/chinese/digital"
```

## 数字转中文大写

```go
digital.DigitalConvert(123)      // "壹佰贰拾叁"
digital.DigitalConvert("0.001")  // "零点零零壹"
digital.DigitalConvert(-123)     // "负壹佰贰拾叁"
```

`DigitalConvert` 使用大写数字逐位读出小数部分，不添加“元”。浮点数转换时省略末尾的零；字符串输入保留小数末尾的零。

## 金额转中文大写

```go
digital.DigitalPrice("10001.05") // "壹万零壹元零伍分"
digital.DigitalPrice("0.10")     // "壹角"
digital.DigitalPrice(0)          // "零元整"
```

`DigitalPrice` 使用“元、角、分、厘”等单位，去除小数末尾的零；整数金额以“整”结尾。

## 输入与限制

- 支持字符串、Go 有符号和无符号整数、`float32`、`float64`、`*big.Int` 和 `*big.Float`。字符串使用普通十进制表示，不支持科学计数法。
- 去除前导零后，整数部分最多支持 48 位。超过限制、包含非数字字符或使用不支持的类型时，返回 `"数位已超过最大值"`；该返回值也用于非法输入。
- 浮点数和 `*big.Float` 固定转换为 13 位小数，可能受浮点精度影响。需要保留精确金额时，请优先传入十进制字符串。
- 金额的小数单位定义到第 13 位；更长的小数不会被拒绝，但超出的非零数字没有对应单位。调用方应自行限制金额小数位数。
