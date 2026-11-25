# 中心平台数据库

数据库文件保存在 `APP_DATA_PATH` 下，时间字段使用 Unix 毫秒。

## SQLite

SQLite 启用 WAL、FULL 同步与外键约束。

### 配置库

`configuration.sqlite` 按网关保存一份完整配置草稿，每次保存覆盖该网关的草稿。发布在同一事务内读取当前草稿、写入配置和版本变更，并删除 `gateway_drafts` 中该网关的记录。

#### gateways

| 项目 | `id` | `name` | `token_digest` | `version` | `report_interval` |
| --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | BLOB | INTEGER | INTEGER |
| 约束 | 非空，主键 | | | | 正数，默认 1000 |
| 说明 | 网关 ID | 网关名称 | 接入凭据的 SHA-256 摘要 | 配置版本，未发布为 0，首次发布为 1，后续单调递增 | 上报间隔，单位为毫秒 |

#### gateway_drafts

| 项目 | `gateway_id` | `config` |
| --- | --- | --- |
| 类型 | TEXT | TEXT |
| 约束 | 非空，主键，引用 `gateways.id` | 非空，合法 JSON |
| 说明 | 网关 ID | 完整草稿，独立于已发布配置 |

#### devices

| 项目 | `id` | `gateway_id` | `version` | `remark` |
| --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | INTEGER | TEXT |
| 约束 | 非空，主键 | 非空，引用 `gateways.id` | | |
| 说明 | 设备 ID | 所属网关 ID | 设备配置版本 | 展示备注，未填写时保存空字符串 |

唯一约束为 `(gateway_id, id)`，供通信配置表引用。索引为 `(gateway_id, version)`。

#### communications

| 项目 | `gateway_id` | `id` | `device_id` | `protocol` | `config` |
| --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | TEXT | TEXT |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空 | | 非空，合法 JSON |
| 说明 | 所属网关 ID | 网关内唯一的通信配置 ID | 所属设备 ID | 通信协议 | 协议配置 |

复合外键 `(gateway_id, device_id)` 引用 `devices(gateway_id, id)`，保证通信配置和设备属于同一网关。唯一约束 `(device_id, id)` 供功能表引用。

#### properties

| 项目 | `device_id` | `id` | `communication_id` | `version` | `remark` | `unit` | `display_scale` | `sampling_interval` | `transform_type` | `store_history` | `config` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | INTEGER | TEXT | TEXT | REAL | INTEGER | TEXT | INTEGER | TEXT |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空 | | | | `NOT NULL DEFAULT 1`，取值范围为 `0` 至 `float64` 最大有限值 | 按功能轮询时为正数，其余可空 | `float32` 或 `float64` | `NOT NULL DEFAULT 1`，`CHECK (store_history IN (0, 1))` | 非空，合法 JSON |
| 说明 | 所属设备 ID | 功能 ID | 所属通信配置 ID | 功能配置版本 | 展示备注，未填写时保存空字符串 | 展示单位，未填写时保存空字符串 | 展示乘数 `displayScale`，按 `float64` 精度保存 | 采集间隔 | 数值类型 | 0 表示不入库，1 表示入库，接口使用布尔值 | 功能配置 |

复合外键 `(device_id, communication_id)` 引用 `communications(device_id, id)`，保证功能与通信配置属于同一设备。索引为 `(device_id, version)` 和 `(device_id, communication_id)`。

## DuckDB

归档与保留策略见 [DuckDB 归档与清理](DuckDB.md)。

### 事件库

`events.duckdb` 保存网关状态快照、App 通信事件、运行故障和管理操作。

#### events

| 项目 | `event_id` | `type` | `gateway_id` | `device_id` | `property_id` | `occurred_at` | `received_at` | `details` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | VARCHAR | VARCHAR | VARCHAR | VARCHAR | VARCHAR | UBIGINT | UBIGINT | JSON |
| 约束 | | | 可空 | 可空 | 可空 | | | |
| 说明 | 事件唯一标识 | [App 事件类型](structure/app-event.md#事件类型) | 关联网关 ID | 关联设备 ID | 关联功能 ID | 业务事实发生时间 | App 接收或本地生成事件的时间 | 事件业务字段，网关状态包含 `version` 和完整 `status`，配置更改包含更改项 |

网关上报的快照作为一条[网关状态事件](structure/app-event.md)保存，关联 `gateway_id`，`occurred_at` 取快照生成时间。按网关 ID、快照时间和内容识别重复快照，去重查询覆盖近期表及已归档文件。
