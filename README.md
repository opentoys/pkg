# pkg

一组基于 Go 标准库的工具包，按功能拆分为独立包，可按需导入。

需要 Go 1.22 或更高版本：

```sh
go get github.com/opentoys/pkg
```

## 工具包

| 包 | 功能 |
| --- | --- |
| [`pkg`](pkg.go) | 泛型辅助函数、错误处理和 `H` 映射类型 |
| [`cache`](cache) | 内存缓存和过期清理 |
| [`captcha`](captcha) | 图形点选验证码生成、验证和前端组件 |
| [`chinese/digital`](chinese/digital) | 数字和金额转中文大写 |
| [`chinese/holiday`](chinese/holiday) | 中国节假日日期判断 |
| [`crypto/aes`](crypto/aes) | AES 加解密与多种工作模式、填充方式 |
| [`crypto/hamcx`](crypto/hamcx) | HMAC 计算 |
| [`crypto/hashx`](crypto/hashx) | 使用指定算法计算哈希 |
| [`crypto/md5x`](crypto/md5x)、[`crypto/sha1x`](crypto/sha1x) | MD5 和 SHA-1 摘要 |
| [`crypto/rsa`](crypto/rsa) | RSA 密钥解析、加解密和签名验证 |
| [`encoding/base58`](encoding/base58)、[`encoding/base62`](encoding/base62) | Base58、Base62 编解码 |
| [`encoding/base64`](encoding/base64) | 可自定义字母表和填充的 Base64 编解码 |
| [`encoding/csv`](encoding/csv) | 结构体与 CSV 编解码，支持字段缓存和 UTF-8 BOM |
| [`encoding/docdb`](encoding/docdb) | 单文件文档数据库，支持 Schema、查询、聚合、索引和事务 |
| [`encoding/jsonx`](encoding/jsonx) | JSON 序列化、结构体复制和注释移除 |
| [`encoding/jwt`](encoding/jwt) | JWT 签名与验证 |
| [`encoding/structx`](encoding/structx) | AVL 树、红黑树、跳表、集合、布隆过滤器和多模式匹配 |
| [`env`](env) | 环境文件解析和结构体解码 |
| [`gopool`](gopool) | 并发任务、限流、重试和重复请求合并 |
| [`injects`](injects) | 基于结构体标签的依赖注入 |
| [`logx`](logx) | 基于 `log/slog` 的 JSON 日志处理器 |
| [`mathx`](mathx) | 数值比较、随机字符串和进制转换 |
| [`net/httpx`](net/httpx) | HTTP 客户端和请求构造 |
| [`net/ipx`](net/ipx) | IP 地址检查、解析和转换 |
| [`net/webx`](net/webx) | HTTP 中间件、路由前缀和 JSON 响应 |
| [`otp`](otp) | 一次性密码生成与验证 |
| [`runtimex`](runtimex) | 调用栈、goroutine 信息和逐行读取 |
| [`runtimex/eventbus`](runtimex/eventbus) | 泛型事件发布与订阅 |
| [`runtimex/osx`](runtimex/osx) | 文件、目录操作和文件搜索 |
| [`runtimex/smtp`](runtimex/smtp) | SMTP 邮件和附件发送 |
| [`runtimex/validate`](runtimex/validate) | 基于结构体标签的参数校验 |
| [`slicex`](slicex) | 切片元素访问 |
| [`stringx`](stringx) | 字符串长度、格式转换和填充 |
| [`stringx/uuid`](stringx/uuid) | UUID 生成与字符串编码 |
| [`zipfs`](zipfs) | 将 ZIP 文件作为文件系统或 HTTP 文件服务 |

## 测试

```sh
go test ./...
```

## 许可证

[MIT](LICENSE)
