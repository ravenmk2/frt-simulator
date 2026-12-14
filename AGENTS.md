# AI Agents 工作规范

frt-simulator：Face recognition terminal simulator

## 目录结构

```txt
frt-simulator/
├── cmd/frt-simulator/   # 程序入口
├── internal/          # 应用私有代码
├── docs/              # 长期维护的开发及部署文档
├── tools/             # 独立 MQTT 实验平台和浏览器测试
├── web/               # 前端源码与构建产物
└── scripts/           # 辅助脚本
```

## 文档索引

文档变化时同步更新

- [README.md](README.md) · 项目介绍和独立测试平台快速入门
- [docs/architecture.md](docs/architecture.md) · 会话、任务、独立设备库、删除恢复和监控指标
- [docs/configuration.md](docs/configuration.md) · 服务、构建版本及设备配置参考
- [docs/deployment.md](docs/deployment.md) · Linux 容器、Windows、数据目录和备份恢复
- [docs/user-guide.md](docs/user-guide.md) · 管理、识别调试、压测场景与 WebSocket、MQTT 故障排查
- [docs/protocol.md](docs/protocol.md) · MQTT 消息矩阵及真机差异
- [docs/development.md](docs/development.md) · 构建、版本注入、测试和验收方法
- [tools/lab/README.md](tools/lab/README.md) · 隔离联测及压力工具参数

过程性需求、验证记录与原始测试结果保存在 `.agents/docs/`，不纳入版本管理。正式文档不包含调试主机、登录信息、签名地址或真实人员资料。
