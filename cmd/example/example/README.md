# Web 服务示例

示例沿用 `injects.Service` 注册组件，并通过结构体的 `inject` 标签注入配置、存储、服务和路由。`go.mod` 引用 `github.com/opentoys/pkg` 和 Go 标准库。

```text
cmd/                  程序入口、配置注册和优雅关闭
internal/config/      环境配置
internal/store/       docdb 初始化与关闭
internal/service/     用户业务逻辑
internal/controller/  HTTP 路由与处理
internal/inject.go    导入需要注册的组件
internal/controller/  包含请求日志中间件
```

```sh
APP_TOKEN=example go run ./cmd # 默认监听 :8123，Ctrl+C 优雅关闭
```

`APP_TOKEN` 是原有配置的必填项；`APP_PORT` 可设置监听地址，`APP_STORE_PATH` 可设置数据库路径。也可在 `.env` 或 `.env.$APP_ENV` 文件中设置这些变量。当前用户接口不使用该 token 做身份验证；原有 `/user/login` 是占位接口，返回 HTTP 501。

```sh
curl -X POST http://localhost:8123/user/ -H 'Content-Type: application/json' -d '{"name":"Alice"}' # 创建用户，返回 id
curl http://localhost:8123/user/ # 用户列表
curl http://localhost:8123/user/USER_ID # 按 id 查询
curl -X POST http://localhost:8123/user/info -H 'Content-Type: application/json' -d '{"id":"USER_ID"}'
```

用户数据存储在本地 docdb 文件，默认路径为 `data.db`。业务错误使用 `webx.Errcode`，HTTP 状态码为 200。示例不包含用户认证。

```sh
go test -race ./...
```
