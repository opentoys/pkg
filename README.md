# pkg

一组基于 Go 标准库的常用工具包，按功能拆分为独立包，可按需导入。

## 要求与安装

需要 Go 1.22 或更高版本。

```sh
go get github.com/opentoys/pkg
```

## 包列表

| 包 | 功能 |
| --- | --- |
| `pkg` | 泛型默认值、错误处理和 `H` 映射类型 |
| [`cache`](cache) | 并发安全的内存缓存和过期清理 |
| [`chinese/digital`](chinese/digital/README.md) | 数字和金额转中文大写 |
| [`chinese/holiday`](chinese/holiday) | 中国节假日日期判断 |
| [`encoding/base58`](encoding/base58)、[`encoding/base62`](encoding/base62) | Base58、Base62 编解码 |
| [`encoding/jsonx`](encoding/jsonx) | JSON 复制、序列化和注释移除 |
| [`encoding/docdb`](encoding/docdb/README.md) | 显式 Schema 的单文件二进制文档数据库，支持类型化查询、索引、聚合和事务 |
| [`env`](env) | 环境文件读取与解析 |
| [`gopool`](gopool) | 并发执行函数 |
| [`injects`](injects) | 基于结构体标签的依赖注入 |
| [`logx`](logx) | 基于 `log/slog` 的 JSON 日志处理器 |
| [`mathx`](mathx) | 数值比较、随机字符串和进制转换 |
| [`net/httpx`](net/httpx/README.md) | HTTP 客户端和请求构造 |
| [`net/webx`](net/webx/README.md) | HTTP 中间件、路由前缀和 JSON 响应 |
| [`runtimex`](runtimex) | 调用栈信息 |
| [`runtimex/validate`](runtimex/validate/README.md) | 结构体标签参数校验 |
| [`slicex`](slicex) | 切片元素访问 |
| [`stringx/hash`](stringx/hash)、[`stringx/uuid`](stringx/uuid) | 哈希和 UUID 字符串 |
| [`zipfs`](zipfs) | 将 ZIP 文件作为文件系统或 HTTP 文件服务 |

## 测试

```sh
go test ./...
```

## 许可证

[MIT](LICENSE)
