# 网关快照结构

状态上报、运行状态查询和状态变动历史共用以下快照结构。字段名采用 Protobuf 写法，时间戳均为 Unix 毫秒。

- `gateway_id`（`string`）。网关 ID，须与当前流的认证身份一致。
- `timestamp`（`integer`）。状态历史使用触发快照的状态变更时间，上报使用所发送快照的生成时间，运行状态查询使用状态读取时间。
- `version`（`integer`）。网关内存中当前生效的配置版本，可为 0。
- `status`（`RuntimeStatus`）。网关运行状态。

## RuntimeStatus

- `device_total`（非负 `integer`）。生效配置中的设备数。
- `connection_total`（非负 `integer`）。生效配置中的通信配置数。
- `property_total`（非负 `integer`）。生效配置中的功能数。
- `connection_issues`（`ConnectionIssue[]`）。仅包含尚未确认或异常的连接，每个连接最多一项。列表为空表示连接均已确认正常。
  - `device_id`（`string`）。所属设备 ID。
  - `communication_id`（`string`）。通信配置 ID，与设备 ID 一起定位连接。
  - `status`（`string`）。`UNKNOWN` 或连接异常码，例如 `FRAME_TOO_LARGE`。
- `storage`（`object`）。各项以 `UNKNOWN` 表示尚未确认，以 `OK` 表示正常，异常时使用对应错误码。
  - `config_database`（`string`）。[本地配置文件的读写状态](#配置文件状态)。
  - `collection_database`（`string`）。[DuckDB 历史库状态](#历史库状态)。
  - `log_file`（`string`）。日志文件读写状态，使用[通用文件错误码](#通用文件错误码)。

能识别具体原因时使用对应错误码，其余失败按操作阶段使用兜底码。具体失败原因由网关日志输出。

### 配置文件状态

- `CONFIG_FILE_MISSING`（`string`）。`version` 指向的配置 JSON 缺失。
- `CONFIG_VERSION_INVALID`（`string`）。`version` 文件内容无效。
- `CONFIG_INVALID`（`string`）。本地配置 JSON 解析失败或内容校验失败。

文件读写异常也使用[通用文件错误码](#通用文件错误码)。首次启动尚无 `version` 文件属于正常初始化。App 下发的候选配置校验失败由配置同步流程处理。

### 通用文件错误码

- `FILE_PERMISSION_DENIED`（`string`）。目录或文件访问被拒绝。
- `FILE_READ_ONLY`（`string`）。文件系统只读。
- `FILE_DISK_FULL`（`string`）。写入时磁盘空间不足。
- `FILE_READ_ERROR`（`string`）。读取失败的兜底码。
- `FILE_WRITE_ERROR`（`string`）。写入、落盘或替换失败的兜底码。

### 历史库状态

- `COLLECTION_DB_PERMISSION_DENIED`（`string`）。数据库文件或目录访问被拒绝。
- `COLLECTION_DB_READ_ONLY`（`string`）。历史库处于只读状态，无法写入。
- `COLLECTION_DB_DISK_FULL`（`string`）。磁盘空间不足，清理并重试后仍无法写入。
- `COLLECTION_DB_LOCKED`（`string`）。数据库文件被其他进程占用，无法获取锁。
- `COLLECTION_DB_CORRUPTED`（`string`）。DuckDB 确认数据库文件损坏。
- `COLLECTION_DB_INCOMPATIBLE`（`string`）。当前 DuckDB 版本无法读取该文件的存储格式。
- `COLLECTION_DB_OPEN_ERROR`（`string`）。数据库打开或初始化失败的兜底码。
- `COLLECTION_DB_WRITE_ERROR`（`string`）。历史数据写入或事务提交最终失败的兜底码。

### 完整示例

以下 JSON 展示快照的字段和值。

```json
{
  "gateway_id": "gateway_001",
  "timestamp": 1794355200000,
  "version": 4,
  "status": {
    "device_total": 1,
    "connection_total": 2,
    "property_total": 4,
    "connection_issues": [
      {
        "device_id": "device_001",
        "communication_id": "MODBUS_TCP:192.168.1.100:502",
        "status": "UNKNOWN"
      }
    ],
    "storage": {
      "config_database": "OK",
      "collection_database": "OK",
      "log_file": "OK"
    }
  }
}
```

[网关 gRPC 状态接口](../gRPC.md#状态消息)

## 网关状态app推送前端结构

网关列表和 WebSocket `snapshot` 消息共用 App 内存中的状态摘要。

- `gatewayId`（`string`）。网关 ID。
- `name`（`string`）。当前发布配置中的网关名称。
- `status`（`object`）。网关状态摘要。
  - `connection`（`string`）。App 与网关的 gRPC 流状态，取值为 `online`、`offline` 或 `unknown`。
  - `device_total`（非负 `integer`）。设备数。
  - `connection_total`（非负 `integer`）。通信配置数。
  - `connection_unknown`（非负 `integer`）。尚未确认的连接数。
  - `connection_issues`（非负 `integer`）。异常连接数。
  - `property_total`（非负 `integer`）。功能数。
  - `property_unknown`（非负 `integer`）。尚未确认的功能数。
  - `property_issues`（非负 `integer`）。采集异常的功能数。
  - `config_database`（`string`）。[本地配置文件的读写状态](#配置文件状态)。
  - `collection_database`（`string`）。[DuckDB 历史库状态](#历史库状态)。
  - `log_file`（`string`）。日志文件读写状态，使用[通用文件错误码](#通用文件错误码)。

当前发布配置未经快照确认时，总数取自该配置，`connection_unknown` 等于 `connection_total`，`property_unknown` 等于 `property_total`，两项 `*_issues` 均为 0。版本匹配后，总数取自匹配快照，未知数和异常数取自 [App 运行视图](../app.md#会话与运行状态)。

存储状态取自最近接受的网关快照，取值为 `unknown`、`ok` 或对应错误码。首份快照到达前为 `unknown`。

### WebSocket 消息示例

`type` 固定为 `snapshot`。消息顶层携带 `gatewayId`，`data` 携带 `name` 和 `status`。HTTP 网关列表项直接包含 `gatewayId`、`name` 和 `status`。

```json
{
  "type": "snapshot",
  "gatewayId": "gateway_001",
  "data": {
    "name": "一号网关",
    "status": {
      "connection": "unknown",
      "device_total": 2,
      "connection_total": 3,
      "connection_unknown": 3,
      "connection_issues": 0,
      "property_total": 6,
      "property_unknown": 6,
      "property_issues": 0,
      "config_database": "unknown",
      "collection_database": "unknown",
      "log_file": "unknown"
    }
  }
}
```
