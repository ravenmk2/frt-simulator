# 部署与备份

## Linux 容器

在源码目录使用 Compose。服务以 UID/GID 10001 运行，根文件系统只读。命名卷 `simulator-data` 挂载到 `/app/data`，保存所有业务数据。HTTP 端口默认只绑定宿主机回环地址。首次访问者能创建管理员，请在对外开放前完成初始化。

```sh
docker compose up --build -d --wait
docker compose ps
curl -fsS http://127.0.0.1:8080/healthz
docker compose logs -f simulator
```

如需独立的测试 Broker 和模拟应答，在 `up` 前加 `--profile lab`。它与模拟器共享网络命名空间，只监听回环地址的 1883 端口。它按默认 Topic 回复 `Online-Ack` 与 `PushAck`，不自动下发名单。建议测试设备开启续传。若外部平台和 lab 同时使用，分别指定不同 Broker。

```sh
docker compose --profile lab up -d --build --wait
docker compose --profile lab logs lab
docker compose --profile lab down
```

远程使用时可通过 SSH 端口转发访问，或让反向代理转发同源 HTTP 和 `/api/ws` 的 WebSocket Upgrade。以 HTTPS 对外提供服务，转发时保留 Host。可以在 `.env` 设置 `FRT_PORT`、`FRT_BIND`、`TZ`、`FRT_RESERVED_IDS` 等参数，详见[配置](configuration.md)。不要把带有真实凭据的文件提交到代码库。

### 镜像构建

`Dockerfile` 先由 Node 构建网页，再由 Go 编译内嵌前端的 Linux 程序，最后生成精简运行镜像。`Dockerfile.release` 给已有同名 Linux 可执行文件的发布流水线使用。构建节点访问默认包源受限时，将以下变量指向组织信任的镜像源。

```sh
GOPROXY=https://goproxy.cn,direct NPM_REGISTRY=https://registry.npmmirror.com docker compose --profile lab build
```

使用宿主机目录时，先创建可写目录，在 Compose 中将挂载替换成 `./data:/app/data`，确保 UID 10001 有读写权限。不要同时启动多个进程写同一目录。若只需运行已构建的镜像，可使用以下命令。

```sh
docker run -d --name frt-simulator --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -v frt-data:/app/data \
  --ulimit nofile=65536:65536 -e TZ=Asia/Shanghai frt-simulator:local
```

## 直接运行

Linux 可执行文件和 Windows 程序都已嵌入 Web 界面，无需另外安装数据库、Node 或图片服务。可按[开发说明](development.md)自行编译。程序默认监听 `:8080`，首次启动建议显式限制在回环地址。

```sh
./frt-simulator -addr 127.0.0.1:8080 -data ./data
```

```powershell
.\frt-simulator.exe -addr 127.0.0.1:8080 -data .\data
```

数据路径相对进程工作目录解析。从不同路径启动会访问不同的数据库。作为系统服务运行时建议明确指定绝对路径，保证时区和文件权限正确。Linux 直接部署时为进程预留足够的文件描述符。每台在线设备至少需要一条 TCP 连接。

## 数据目录

首次启动时指定空的 `-data` 目录或容器卷，服务会自动创建管理库和审计库。每台设备在创建时获得独立的数据库。后续启动请复用同一目录，每个目录只允许一个实例访问。

设备目录、管理库、审计库、共享照片、批次恢复文件和删除暂存目录必须在同一个持久卷上。运行中请通过管理界面删除设备，避免手动移动或删除已打开的数据库。不要清空 `tmp/` 或 `trash/`，启动恢复会用到它们。各文件的用途见[系统架构](architecture.md)。

## 备份、恢复与升级

1. 停止压测、等待需要确认的记录完成。停止服务，使用实验配置时包含 `--profile lab`。
2. 备份整个数据目录或命名卷。数据库与 Blob 必须对应同一时刻，勿只复制 `simulator.db`。数据库中有人员资料和连接密码，备份按敏感文件保管。
3. 例如使用 Compose 命名卷，在项目根目录执行以下命令。将归档放到受保护的位置。

```sh
docker compose --profile lab stop
docker compose run --rm --no-deps -T --entrypoint tar simulator -C /app/data -czf - . > frt-data.tar.gz
```

4. 恢复时向空卷解压，核实可写权限和配置。确认 Broker 与设备编号属于测试环境，再启动服务。启用的设备与运行中的任务会自动恢复。
5. 升级前保留旧镜像与备份，执行 `docker compose up -d --build --wait`，检查健康、登录、人员库及文件完整性。回退时同时还原匹配的数据备份。

`docker compose down -v` 会删除卷，不能用于日常停机。不要把含数据的镜像或备份分发给其他环境。
