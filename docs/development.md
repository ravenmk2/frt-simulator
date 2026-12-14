# 开发与验证

使用 Go 1.26.4、Node.js 24、npm。正式构建采用纯 Go SQLite，非 Windows 且启用 CGO 时通过 `go-sqlite3` 运行。Windows 使用纯 Go 驱动，避免不同 MinGW 工具链对 SQLite Windows API 声明的差异。前端依赖由 `web/package-lock.json` 固定。

## 初次构建

先构建前端，Go 的 `web/embed.go` 需要 `web/dist`。在项目根目录执行以下命令。

```sh
npm ci --prefix web
npm test --prefix web
npm run build --prefix web
CGO_ENABLED=0 go build -o dist/frt-simulator ./cmd/frt-simulator
./dist/frt-simulator -addr 127.0.0.1:8080
```

Windows PowerShell 示例。

```powershell
npm ci --prefix web
npm run build --prefix web
$env:CGO_ENABLED = '0'
go build -o dist/frt-simulator.exe ./cmd/frt-simulator
.\dist\frt-simulator.exe -addr 127.0.0.1:8080
```

独立开发界面时，在另一个终端执行 `npm run dev --prefix web`，Vite 将 `/api` 和 WebSocket 请求代理到本机 8080。修改前端后需要重新生成 `dist` 并重新编译二进制。`bash scripts/build.sh` 可生成多个操作系统和架构的文件。

## 控制台版本

菜单底部显示构建时的 `git describe --tags --always --dirty` 结果，点击整行可在新标签页打开 GitHub 仓库。Vite 在启动或构建时优先读取 `FRT_VERSION`，否则执行上述 Git 命令，无法读取时显示 `dev`。切换提交或创建标签后，重新构建前端和 Go 程序才能更新内嵌版本。

`scripts/build.sh`、GitHub Actions 开发镜像和发布流程将同一版本写入前端与 Go 启动日志。直接执行 `go build` 时可通过 `-ldflags "-X main.version=…"` 指定日志版本。Docker 源码构建见 [Compose 变量](configuration.md#compose-变量)。

## 测试层次

1. 运行 `go vet ./...`、`go test -count=1 ./...`、`golangci-lint run ./...`。支持 CGO 和竞态检测的开发机另跑 `CGO_ENABLED=1 go test -race ./...`。主模块覆盖权限、任务边界、共享文件、重试和真实 TCP 报文。
2. 执行 `npm test --prefix web` 测试数据转换与组件。浏览器测试必须对重新构建的内嵌版本运行，才能检查生产分包、路由和 API 协作。
3. 运行独立工具的 `-check`，使用临时目录和回环 Broker 核对接入、丢失确认、人员、图片、补报和进程重启。详见[实验工具](../tools/lab/README.md)。
4. 启动 Compose 实验模式，创建多个终端和任务，确认上报完毕后重启，复核数据及在线状态。使用与生产、真机和业务平台隔离的 Broker 做容量测试。
5. 容量目标为 1000 台在线、每台 1000 人。用 100、500、1000 台活跃终端每隔 1～3 秒上报，分别测无图和全图。稳定性场景为 1000 台在线、100 台活跃持续 2 小时。记录机器、构建版本、照片大小、阶段时长、在线下限、收件数、投递失败、确认与积压、CPU 和堆内存，勿将单机回环吞吐直接作为外部平台容量。

### 浏览器测试

```sh
cd tools/e2e
npm ci
npx playwright install chromium --only-shell
npm test
```

默认测试 `dist/frt-simulator`，Windows 追加 `.exe`。可用 `FRT_BIN` 指向其他二进制，用 `FRT_CHROMIUM` 指定已安装的 Chromium 测试程序。每次启动独立实例、随机回环端口和测试账号，数据库、截图及失败信息在忽略的 `tools/e2e/test-results/`。

### 整栈协议测试

```sh
cd tools/lab
go test ./...
go run . -sim ../../dist/frt-simulator -check
```

## 代码和文档约定

- `internal/store` 负责 SQLite、共享文件和有界消息缓存。管理库、设备库和审计库的 DDL 分别维护在 [schema/](../internal/store/schema/) 下的 `simulator.sql`、`device.sql`、`audit.sql`，由 `go:embed` 嵌入。数据库测试使用临时目录，覆盖跨库批次、删除、目录恢复和连接回收。`internal/terminal` 处理 MQTT。`internal/scheduler` 管理任务。`internal/server` 提供同源 API、认证、审计和状态流。
- 协议变更先补充报文测试，注明对应协议章节和已实测的行为。避免将模拟器暂定行为记作真机事实。
- 按功能组织独立提交。长期维护的文档放在 `docs/` 并更新 `AGENTS.md` 索引。过程性需求、调查和原始压测数据在忽略的 `.agents/docs/`。不要提交账号、签名 URL、真实人员资料、照片、运行数据或临时服务地址。
