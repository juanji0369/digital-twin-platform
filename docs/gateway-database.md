# 网关本地存储

数据库时间字段使用 Unix 毫秒。

## 配置文件

`GATEWAY_CONFIG_DIR` 指定配置目录，默认 `./data/gateway/config`。

### 生效配置

| 文件 | 内容 |
| --- | --- |
| `config.<version>.json` | 全量配置或合并增量后的完整运行配置 |
| `version` | 十进制版本号，用于定位最近成功保存的配置 JSON |

运行配置取自合并后的 [gRPC 配置响应](gRPC.md#拉取增量配置)。JSON 根字段为 `reportInterval` 和 `devices`。设备包含 `id` 和 `communication`。通信配置包含 `id`、`protocol`、连接参数 `config`，并按协议保存轮询 `requests[]` 和订阅 `subscriptions[]`。

每条请求保存 `id`、`samplingInterval`、下属 `properties[]` 及解码后的[协议专用请求参数](structure/gateway-configuration.md#协议参数)，请求参数与通用字段同级。功能保存 `id`、`transformType`、`storeHistory` 和解码后的协议参数 `config`。运行字段的取值和默认值沿用配置响应，`transformType` 使用 `float32` 或 `float64`。

### 更新

1. 将完整运行配置写入同目录的临时文件并同步落盘，原子重命名为新版本的 JSON 文件，再同步目录。
2. 将新版本号写入同目录的临时文件并同步落盘，原子替换 `version`，再同步目录。
3. 新版本确认落盘后清理旧版本 JSON。更新中断时，启动仍从 `version` 指向的文件恢复。

## 日志文件

网关使用 [Timberjack](https://pkg.go.dev/github.com/DeRuina/timberjack#Logger) 保存 JSON Lines 诊断日志，默认目录为 `./data/gateway/logs`。

- 当前文件为 `gateway.jsonl`。轮转文件名为 `gateway-<轮转时间>-<原因>.jsonl`。
- `RotateAt` 设为 `00:00`，按 UTC 日期轮转。`MaxSize` 设为 `8`，单文件达到大小上限时也轮转。
- `MaxBackups` 设为 `3`，由 Timberjack 清理最旧的备份。当前文件和三份备份的保留预算为约 32 MiB。

## DuckDB

`BUSINESS_DATA_PATH/gateway.duckdb` 保存采集历史和状态变动历史。归档与保留策略见 [DuckDB 归档与清理](DuckDB.md)。

### 采集历史

#### history

保存启用入库的[采集结果](structure/gateway-sample.md#采集数据结构)。

| 项目 | `device_id` | `property_id` | `collected_at` | `value_float32` | `value_float64` | `transform_type` | `code` | `stored_at` | `archive_id` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | VARCHAR | VARCHAR | UBIGINT | FLOAT | DOUBLE | VARCHAR | VARCHAR | UBIGINT | VARCHAR |
| 约束 | 联合主键 | 联合主键 | 联合主键 | 可空 | 可空 | 非空 | 可空 | | 可空，默认 NULL |
| 说明 | 采集时的设备 ID | 采集时的功能 ID | 结果到达网关的时间 | float32 有限数值 | float64 有限数值 | 采集时的数值类型 | 异常结果的统一错误码 | 本地写入时间 | 归档任务 ID |

同一设备、功能和采集毫秒只保留最后收到的结果，覆盖时同时更新结果字段和 `stored_at`。归档前须完成对应时间范围内的采集结果写入。

按设备查询时，以 `collected_at`、`property_id` 排序并分页。配置删除后，历史仍保留采集时的设备和功能 ID。

结果字段的 CHECK 约束允许以下组合。

| 结果 | `transform_type` | `value_float32` | `value_float64` | `code` |
| --- | --- | --- | --- | --- |
| float32 正常结果 | float32 | 非 NULL | NULL | NULL |
| float64 正常结果 | float64 | NULL | 非 NULL | NULL |
| 异常结果 | float32 或 float64 | NULL | NULL | 非空错误码 |

### 状态变动历史

#### status_history

保存每次状态变更触发的完整[网关快照](structure/gateway-snapshot.md)。

| 项目 | `event_id` | `gateway_id` | `occurred_at` | `version` | `status` | `archive_id` |
| --- | --- | --- | --- | --- | --- | --- |
| 类型 | VARCHAR | VARCHAR | UBIGINT | UBIGINT | JSON | VARCHAR |
| 约束 | | | | 可为 0 | | 可空，默认 NULL |
| 说明 | 本地记录 ID，用于同毫秒稳定排序 | 快照所属网关 ID | 状态变更触发时间，取快照的 `timestamp` | 快照对应的生效配置版本 | 快照的完整 `RuntimeStatus` | 归档任务 ID |

按 `occurred_at`、`event_id` 排序并分页。
