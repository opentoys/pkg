# Web 项目模板生成器

```sh
go run ./cmd/example -module example.com/myapp -dir ./myapp # 创建新项目并替换 module 和内部导入路径
cd myapp
APP_TOKEN=example go run ./cmd # 启动示例服务
```

`-dir` 必须是不存在的目录；生成器不会覆盖已有项目。模板包含 `injects.Service` 依赖注入、docdb 存储、用户接口和启动说明。生成项目的 `go.mod` 引用模板指定版本的 `github.com/opentoys/pkg`；本地开发时可按需使用 `go mod edit -replace` 指向本仓库。
