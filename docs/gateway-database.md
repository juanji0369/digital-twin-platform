# 网关本地存储

数据库时间字段使用 Unix 毫秒。

## 配置文件

`GATEWAY_CONFIG_DIR` 指定配置目录，默认 `./data/gateway/config`。

### 生效配置

| 文件 | 内容 |
| --- | --- |
| `config.<version>.json` | 全量配置或合并增量后的完整运行配置 |
| `version` | 十进制版本号，用于定位最近成功保存的配置 JSON |

运行配置取自合并后的 [gRPC 配置响应](gRPC.md#拉取增量配置)。磁盘配置用于启动恢复，配置响应含有保留 ID 时也用作合并基线。JSON 根字段为 `reportInterval` 和 `devices`。设备包含 `id` 和 `communication`。通信配置包含 `id`、`protocol`、连接参数 `config`，并按协议保存轮询 `requests[]` 和订阅 `subscriptions[]`。

每条请求保存 `id`、`samplingInterval`、下属 `properties[]` 及解码后的[协议专用请求参数](structure/gateway-configuration.md#协议参数)，请求参数与通用字段同级。功能保存 `id`、`transformType`、`reportAllSamples`、`priorityReport` 和解码后的协议参数 `config`。运行字段的取值和默认值沿用配置响应，`transformType` 使用 `float32` 或 `float64`。

### 更新

平台配置在运行时生效后写盘一次。写入失败记入诊断日志，网关继续使用已生效的运行状态。下次同步需要的磁盘基线不可用时，以版本 `0` 拉取全量。

1. 将完整运行配置写入同目录的临时文件并同步落盘，原子重命名为新版本的 JSON 文件，再同步目录。
2. 将新版本号写入同目录的临时文件并同步落盘，原子替换 `version`，再同步目录。
3. 新版本确认落盘后清理旧版本 JSON。更新中断时，启动仍从 `version` 指向的文件恢复。

## 日志文件

网关使用 [Timberjack](https://pkg.go.dev/github.com/DeRuina/timberjack#Logger) 保存 JSON Lines 诊断日志，默认目录为 `./data/gateway/logs`。

- 当前文件为 `gateway.jsonl`。轮转文件名为 `gateway-<轮转时间>-<原因>.jsonl`。
- `RotateAt` 设为 `00:00`，按 UTC 日期轮转。`MaxSize` 设为 `8`，单文件达到大小上限时也轮转。
- `MaxBackups` 设为 `3`，由 Timberjack 清理最旧的备份。当前文件和三份备份的保留预算为约 32 MiB。
- 文件写入失败时将错误输出到标准错误。

## 补传缓存

SQLite 文件 `BUSINESS_DATA_PATH/gateway.sqlite` 暂存因流不可用或连接错误未能发送的普通采集批次和状态快照，以及[停机排空](gateway.md#停机排空)时未获确认的普通采集尾批。停机排空以 SQLite 事务提交成功为落盘依据。

普通采集批次和状态快照各自维护接收切片和写入切片。上报模块将待补传数据追加到对应的接收切片。后台写入协程轮流处理两类待写数据，每次交换对应切片，在切片锁外按入队顺序批量提交 SQLite 事务。写入期间，新数据继续追加到接收切片。事务结束后清空并复用写入切片。事务失败时记录错误和丢弃的条目数量，并更新补传缓存状态。

补传缓存使用 SQLite WAL 模式，两类队列共用 1 GiB 磁盘预算，计入主库和 WAL。每批写入前检查文件占用、主库可复用页和本次事务所需空间，为 WAL 写入和 checkpoint 留出余量。额度不足时先尝试回收 WAL，仍不足则丢弃本次待写条目，保留已缓存条目，并在网关诊断日志中记录本次丢弃的条目类型（普通采集批次或状态快照）和数量。

两类数据各自从队首分批读取，读事务在 gRPC 发送前结束。`Send()` 成功后以事务删除对应条目，发送失败则保留，重连后继续。数据库打开、写入或删除失败时，补传缓存将状态变化交给状态管理，更新[补传缓存状态](structure/gateway-snapshot.md#补传缓存状态)。

### 普通采集补传缓存

缓存普通采集批次，包括已降级的重点批次，通过 [`ReportHistoricalSamples`](gRPC.md#补传历史采集批次) 补传。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `queue_id` | INTEGER PRIMARY KEY AUTOINCREMENT | 递增的入队顺序，补传后按此标识删除。 |
| `report` | BLOB，非空 | 原样序列化的 [`CollectionReportReq`](structure/gateway-sample.md#采集数据上报结构)，保留批次时间、配置版本及各样点携带的时间。 |

### 状态快照补传缓存

`pending_status_snapshots` 保存待通过 [`ReportHistoricalStatusSnapshots`](gRPC.md#补传历史状态快照) 补传的快照。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `queue_id` | INTEGER PRIMARY KEY AUTOINCREMENT | 递增的入队顺序，补传后按此标识删除。 |
| `snapshot` | BLOB，非空 | 原样序列化的 [`StatusReportReq`](structure/gateway-snapshot.md)，保留快照生成时间和生效配置版本。 |
