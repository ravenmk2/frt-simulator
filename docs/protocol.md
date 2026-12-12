# MQTT 联调说明

模拟器运行在终端一侧。每台设备独立连接 Broker，平台负责发送指令、确认上线和接收记录。本文依据《人脸识别一体机 MQTT 协议 V2.0.3》及 2026-12-12 的两台开发机抽样，括号内为协议章节号。

## 先完成上线握手

平台先订阅上下线、心跳和需要接收的业务主题，再启动设备。下表中 `B` 表示该设备的下行主题，默认为 `mqtt/face/{ID}`。模拟器将 `{ID}` 替换成设备编号，同一个编号也用于 MQTT Client ID 和 `info.facesluiceId`。

| 默认主题 | 方向 | 消息 |
| --- | --- | --- |
| `mqtt/face/basic` | 设备 → 平台 | `Online`、`Offline` |
| `mqtt/face/heartbeat` | 设备 → 平台 | `HeartBeat`，无需回复 |
| `B` | 平台 → 设备 | 所有下行命令，包括 `Online-Ack` 和 `PushAck` |
| `B/Ack` | 设备 → 平台 | 下行命令的执行结果，例如 `EditPerson-Ack`、`PushAck-Ack` |
| `B/Rec` | 设备 → 平台 | `RecPush` 认证及控制记录 |
| `B/Snap` | 设备 → 平台 | `StrSnapPush` 陌生人抓拍 |

1. 设备订阅 `B` 后进入 `waiting`，向上下线主题发送 `Online`。此时网络已连接，普通识别任务仍等待业务上线。
2. 平台将下面的占位值替换为收到的设备编号，向 **`B`** 发布确认。设备编号不匹配或结果未成功时，设备继续发送 `Online`，默认间隔 10 秒。
3. 确认成功后状态变为 `online`，设备开始发送积压记录。主动断开时 `Offline` 带设备时间，异常掉线时由 Broker 发送无时间字段的遗嘱。重连后重新握手。

```json
{"operator":"Online-Ack","info":{"facesluiceId":"<ID>","result":"ok"}}
```

传输使用 MQTT 3.1.1，支持 TCP、TLS 和用户名密码。默认清理会话、QoS 0、不保留消息，底层 Keep Alive 和应用心跳均为 60 秒。管理端可以分别设置 `clean`、`qos`、`keepAlive`、`heartbeat`、`onlineRetry`、`reconnect` 及各主题。首次连接、重连和重启共用上线速率限制。

## 命令支持矩阵

一般请求含 `operator`、`messageId`、`info`。平台每条命令使用独立的 `messageId`，按设备主题和该值关联回执。常规回执的 `operator` 加 `-Ack`，成功时 `code` 为字符串 `"200"`，`info.result` 为 `"ok"`。失败时参考 `info.detail` 和各接口错误码。个别成功回执例外见下文。下行 JSON 使用 UTF-8，单包上限为 1 MiB，包含 Base64 编码后的数据和 JSON 开销。

| 范围 | 下行 operator | 实现行为 |
| --- | --- | --- |
| 人员写入（5.1.1） | `EditPerson` | 按设备内唯一的 `customId` 新增或更新。新增带 `pic` 或 `picURI`，无图更新保留原照片和 `personId`。连续写入建议等待上一条回执。 |
| 批量人员（5.1.2） | `EditPersonsNew`、`QueryProgress` | 每批 1–1000 人，`info` 为人员数组。新增照片只支持 `picURI`。处理期间拒绝其他人员写操作，进度 `Status` 为 `"3"`，空闲为 `"0"`。整批成功仍须检查 `AddErrInfo`。 |
| 删除（5.1.3） | `DelPerson`、`DeletePersons` | 单个按 `customId` 删除，批量用 `info.customId` 数组，最多 200 人。保留历史记录和仍被引用的照片。 |
| 清库（5.1.3） | `DeleteAllPerson` | 必须传 `info.deleteall=1`。删除该设备人员及全部历史记录，回执后重启模拟会话。 |
| 查询（5.1.4） | `QueryPerson`、`SearchPerson`、`SearchPersonList` | 分别获取人员编号集合、单人详情、分页列表。列表支持姓名或编号关键字、时间、类型、性别和卡号筛选。偏移 `BeginNO` 从 0 起，`RequestCount` 默认 1000，最多 2000，列表无图。 |
| 业务确认（6.1–6.3） | `PushAck` | 仅在断网续传开启时使用。按记录类型和 ID 确认，设备返回 `PushAck-Ack`。 |
| 手动补报（6.4–6.5） | `ManualPushRecords`、`ManualPushSnaps` | 按 `TimeS`、`TimeE` 查询，回执给出 `RecordNum`，随后在原记录主题推送。待发送或待确认的 `pending` 记录不参与计数和手动重推，继续原有发送流程。无可重推记录返回 `466`，未启用对应上传返回 `467`。 |
| 设备管理（7.1、7.3） | `Versions`、`RebootDevice` | 返回设定的软件版本和模拟器可执行文件时间。重启只重建对应会话，默认等待 3 秒。 |
| MQTT 配置（8.6） | `GetMQTTconfig`、`UpMQTTconfig` | 支持上传开关、方向、心跳、上下线和心跳主题、续传开关和起点。修改 Keep Alive 或遗嘱主题会重建连接。 |
| 校时（8.7） | `GetSysTime`、`SetSysTime` | 每台设备单独保存相对系统时间的秒偏移，主机时间不变。 |
| 门禁模拟（7.5、8.3） | `GetDoorconfig`、`UpDoorconfig`、`Unlock` | 模拟开门方式、识别阈值、复位间隔、远程开门和平台确认事件。无物理输出。 |

`EditPersonsNew` 和 `DeletePersons` 顶层都需要 `DataBegin="BeginFlag"`、`DataEnd="EndFlag"` 和与数组长度一致的 `PersonNum`。例子中的编号应替换为当前设备已有的测试人员编号。

```json
{
  "operator": "EditPersonsNew",
  "messageId": "batch-1",
  "DataBegin": "BeginFlag",
  "PersonNum": 1,
  "info": [{"customId": "<人员编号>", "name": "联调人员"}],
  "DataEnd": "EndFlag"
}
```

## 上报、确认和补报

- `RecordUploadType` 为 0 时只保留本地记录，为 1 时默认带图，为 2 时默认无图。陌生人的 `StrangerUploadType` 定义相反，0 表示上传，1 表示关闭。单次识别和任务可以显式选择是否附图。没有可用照片时省略 `pic`。
- 已保存的记录引用了无法读取的照片时，设备继续发送无图报文，保留原记录 ID 和确认流程。消息跟踪会显示本地 `PhotoUnavailable` 事件，包含记录类型和编号，省略人员信息、文件路径和照片哈希。可通过文件完整性检查定位缺失的文件。
- `ResumefromBreakpoint` 默认为 0，发布成功后状态为 `sent`。设为 1 时至少开启一种上传，记录以 `pending` 保存，每种类型分别等待确认。确认后变为 `acked`。MQTT 传输层确认不会替代业务确认。
- 平台从 `RecPush.info.RecordID` 取认证记录 ID，填写类型 2。从 `StrSnapPush.info.SnapID` 取抓拍 ID，填写类型 1。类型和 ID 接受整数或十进制字符串。下例的 ID 需要替换为待确认记录的值。
- 默认 10 秒未收到正确确认会重发同一条记录，间隔可通过 `ackTimeout` 调整。平台按设备、记录类型和记录 ID 去重。设备重启后从 SQLite 继续发送待确认记录。手动重推的时间窗口和当前进度只在当前会话中保留。

```json
{
  "operator": "PushAck",
  "messageId": "confirm-1",
  "info": {"PushAckType": 2, "SnapOrRecordID": "<RecordID>"}
}
```

通过 `UpMQTTconfig` 开启续传时，`BeginTime` 默认取启用时间。显式提供起点会将该时刻及之后、已开启上传的相应历史记录重新标为待发送。积压发送完成后推进起点。时间窗口建议用 `YYYY-MM-DDTHH:mm:ss`，设备回传本地时间 `YYYY-MM-DD HH:mm:ss`，两种格式均可解析。

模拟器以 `PushType="0"` 表示常规上报和自动续传，手动重推为 `"2"`。认证记录的 `Sendintime` 为整数，实时为 1，补报为 0。记录 ID 在同一个数据库全局递增，跨设备和不同类型的记录会产生编号间隔。Web 单条重报要求设备已上线、相应上传开启，记录本身处于待发送状态或同类型正忙时会拒绝。接口成功表示已排队。

## 门禁场景与兼容性

`Direction` 的 0、1、2 分别对应上报字段 `direction` 的 `entr`、`exit`、`unknow`。未指定识别结果时，空人员编号或低于阈值进入抓拍流程，黑名单拒绝、有效期外无权限。指定结果可模拟允许、拒绝、待核验及无权限。

| OpendoorWay | 模拟逻辑 |
| --- | --- |
| 0 | 本地人脸验证，拒绝远程 `Unlock`。 |
| 1 | 人脸事件走抓拍流程，可通过 `Unlock` 模拟远程开门。 |
| 2 | 人脸和远程两种方式均可使用。 |
| 3 | 先启用识别上传和断网续传，再切换到模式 3。关闭任一项前须先切回其他模式。允许的识别转为 `VerifyStatus="22"`，平台在 `PushAck.info` 中附 `openDoor` 的 0 或 1。仅本次实时待核验记录产生对应门禁事件，重复确认、超时重发和历史重推不会再触发。 |

### 真机抽样差异

- 协议 1.4 写明 QoS 1 和底层心跳 30 秒。两台实测均使用清理会话、Keep Alive 60 秒、订阅 QoS 0。采集到的应用心跳间隔约 60 秒，心跳和命令回执 QoS 均为 0。模拟器沿用这组默认值。
- `QueryPerson` 的实测计数为字符串 `totalPersonNum` 和 `queryPersonNum`，首字母小写。`customId` 使用逗号分隔，末尾没有逗号。
- `SearchPerson` 使用 `creatTime`，指定 `Picture=1` 时照片在回执顶层的 `pic`。查找或删除不存在的人员返回 `"464"`、`personId="0"` 和 `detail="not people!"`。
- `SearchPersonList` 成功回执的 `code` 是数字 200，`info` 没有 `result`。单查性别是字符串，列表性别是数字。样本出现两者取值不同的情况，模拟器仅转换类型，保留原值。
- `GetSysTime` 实测成功回执没有 `code`。`GetMQTTconfig` 的 `BeginTime` 用空格分隔。续传开关读取时使用 `ResumefromBreakpoint`，写入兼容协议表格的 `ResumefromBreakponit` 拼写。
- 两台设备的 `GetDoorconfig` 均返回 `409`。模拟器为门禁联调实现了协议中的读写逻辑。真机未验证主动上下线、遗嘱、重发间隔、批量写入、配置写入、开门或记录上报，这些行为依据协议和隔离测试实现。

## 数据与测试边界

注册照片接受 JPEG 或 PNG，`pic` 可传 Base64 数据 URI，`picURI` 由服务端通过 HTTP(S) 下载，支持内网对象存储。上报照片使用数据 URI。模拟器只检查图片格式和大小，不检测人脸、活体、重复身份或相似度。模拟器不实现视频处理、旧版批量接口、完整通行策略、按次数自动删除临时名单、固件和外设交互。外设相关参数可读写部分值，不会触发外设上报。

Web 消息跟踪对凭据、照片、下载地址、姓名、人员编号、证件和联系方式等已知字段脱敏，批量数组仅显示数量。主题、设备编号、消息编号和部分业务字段仍可见。预览使用记录 ID 和照片占位符，不写入记录、照片或发送队列，但会显示其他实际业务字段。分享预览、历史记录或抓包前应另行检查个人信息。

在仓库根目录运行 `go test ./internal/terminal` 可验证会话、协议字段、重试和重连。测试使用临时数据库与本机回环连接。构建模拟器后，在 `tools/lab` 目录运行 `go run . -check -sim <模拟器可执行文件绝对路径>`，可用独立 Broker 和测试平台验证设备隔离、丢包、进程重启及数据恢复。
