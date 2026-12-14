# FRT Simulator · 人脸识别终端模拟器

[![Test](https://github.com/ravenmk2/frt-simulator/actions/workflows/test.yml/badge.svg)](https://github.com/ravenmk2/frt-simulator/actions/workflows/test.yml) [![License](https://img.shields.io/github/license/ravenmk2/frt-simulator)](LICENSE)

在浏览器里批量管理虚拟人脸终端，调试 MQTT 人员下发、识别上报和补传，复现门禁、闸机和高峰通行负载。每台设备独立连接 Broker，使用独立的 SQLite 文件保存人员、配置、识别记录和任务。相同照片在本地按内容共享。

模拟器按参数生成识别结果，不运行真实人脸算法。支持的消息、真机差异和限制见 [MQTT 联调说明](docs/protocol.md)。

首次启动时使用空数据目录或容器卷，详见[数据目录](docs/deployment.md#数据目录)。

## 用独立测试平台跑通第一条记录

在项目根目录执行以下命令。需要 Docker Compose v2 或以上版本。

```sh
docker compose --profile lab up -d --build --wait
```

1. 在本机打开 [控制台](http://127.0.0.1:8080)，创建管理员。系统没有预设账号。
2. 在「设备管理」创建 `SIM-0001`，保持默认 Broker 地址 `tcp://127.0.0.1:1883`，开启断点续传，保存后启动设备。
3. 等待业务上线。在「人员管理」添加一个人，可选上传测试照片。
4. 在人员行点击「识别」，预览上报报文并生成记录。在「识别调试」查看确认状态，在「实时消息」核对 `RecPush` 和 `PushAck`。
5. 在「模拟任务」面向设备或分组创建任务，选择间隔和停止条件。运行概览每秒更新。

`lab` 只在容器回环地址上提供 Broker 和应答程序。已有平台时用 `docker compose up -d --build` 启动模拟器并填写实际 Broker。切换前先执行 `docker compose --profile lab down`。普通 `down` 保留数据卷。

## 文档

- [部署与备份](docs/deployment.md) · Docker、Linux、Windows、持久化和升级
- [配置](docs/configuration.md) · 服务参数、设备模板与连接选项
- [使用手册](docs/user-guide.md) · 设备、人员、任务、调试及排错
- [MQTT 协议](docs/protocol.md) · 消息矩阵、握手示例及兼容性
- [系统架构](docs/architecture.md) · 设备生命周期、任务、共享文件和运行指标
- [开发与验证](docs/development.md) · 编译、自动化测试和提交约定
- [隔离压测工具](tools/lab/README.md) · 丢包、延迟、协议断言及阶梯负载
