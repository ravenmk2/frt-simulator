# 本地协议联测与压测

此目录为独立 Go 模块。工具内嵌 Mochi MQTT，只监听 `127.0.0.1`，没有外部 Broker 或平台地址参数。指定 `-sim` 时会在系统临时目录启动一个全新的模拟器，使用随机 HTTP 端口和临时凭据，正常退出或收到 Ctrl+C 后清理。工具只向这个实例写入数据，并会在重启测试中强制结束自己启动的进程。

## 构建和快速验证

先在仓库根目录按主项目说明构建前端。以下命令在 PowerShell 中执行，Linux 下将 `.exe` 后缀去掉，改用 `export CGO_ENABLED=0` 和对应的临时路径。

```powershell
$env:CGO_ENABLED = "0"
$sim = Join-Path $env:TEMP "frt-simulator-test.exe"
go build -o $sim ./cmd/frt-simulator
Set-Location tools/lab
go test ./...
go run . -sim $sim -check
```

`go test` 使用临时 MQTT 客户端验证 Broker、应答和参数解析。`-check` 使用两个模拟终端，检查下列行为，失败会返回非零退出码。

- 丢弃首个上线回执，其余回执延迟 50 毫秒，检查重试、心跳和状态。
- 匹配响应主题、设备、`messageId`、操作名和错误码类型。检查版本、时间、配置、人员增改查删、跨设备隔离、照片保留、批量部分成功。
- 丢弃首个识别回执，验证两次发送只产生一条已确认记录。检查陌生人上报和两种手动重推。
- 再丢弃一次回执并中断本机 MQTT 连接，检查遗嘱、重连、未确认记录补报。随后重启本地进程，检查设备、人员和照片持久化。

只需运行 Broker 和模拟平台时，可用 `go run . -port 18883 -delay 50ms -drop-every 10`。客户端应使用默认主题、与终端编号一致的 Client ID，并启用断点续传。平台在收到 `Online` 后回复 `Online-Ack`，对 `RecPush` 和 `StrSnapPush` 回复 `PushAck`。仅在本机隔离测试中使用，监听端口未设置认证。

## 多阶段负载

```powershell
go run . -sim $sim -devices 1000 -people 1000 -rate 100 -stages "100:0:1m,100:100:1m,500:0:1m,1000:0:1m,1000:100:1m" > stages.jsonl
go run . -sim $sim -devices 1000 -people 1000 -stages "100:0:2h" -sample 30s > stability.jsonl
```

每一段按 `活跃台数:带图百分比:持续时间` 填写。每台活跃设备随机选人，默认每隔 1–3 秒生成一次成功识别。阶段结束后停止任务，等待上报和回执完成，再清理任务进入下一阶段。阶段之间沿用人员和历史记录。大规模造数会占用临时磁盘，带图压测同时消耗 CPU 与回环带宽。

| 参数 | 作用 |
| --- | --- |
| `-devices`、`-people` | 总设备数、每台人员数。全部人员共享一张内存生成的 320×320 灰度 JPEG |
| `-rate` | 每秒允许启动的设备数 |
| `-min-ms`、`-max-ms` | 每台设备两次事件之间的时间范围，单位毫秒 |
| `-skip-online`、`-skip-push` | 全局丢弃前 N 条上线回执或上报回执 |
| `-drop-every`、`-delay` | 全局每隔 N 条丢弃一条上报回执、延迟剩余上线和上报回执。默认均为零 |
| `-sample` | 输出统计的间隔，默认 10 秒 |

标准输出为 JSON Lines，错误写入标准错误。保留原始输出可核对每个阶段。

- `startup` 给出启动后的模拟器统计。`sample` 包含模拟器统计、平台计数、Broker 实际连接数和累计字节数。
- `result.records` 是历史记录增量，`reports` 是实际收到的识别上报次数，含重发。`recordsPerSecond` 为前者除以该阶段运行秒数，时间包含任务创建与停止，不含等待剩余回执的时间。
- `minOnline`、`peakMemory`、`peakPending` 从采样值计算，可能漏掉采样间隔内的尖峰。内存口径与模拟器 `/api/stats` 一致，不含独立的测试工具进程。
- `newOnline` 是阶段内新增的上线通知次数，重试上线也会计入。`lostAcks` 是主动丢弃的回执数。`final` 是平台累计计数，需结合进程退出码判断结果。
- 共享一张图片主要验证传输、去重和调度性能。不同图片的磁盘容量、外部存储访问和生产平台限流需要单独测试。
