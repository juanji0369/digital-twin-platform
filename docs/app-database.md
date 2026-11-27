# 中心平台数据库

App 使用一个启用 TimescaleDB 扩展的 PostgreSQL 数据库。网关登记和配置使用 PostgreSQL 普通表，平台事件、采集历史和状态快照历史使用 TimescaleDB 超表。接口时间使用 Unix 毫秒，数据库时间列使用 `TIMESTAMPTZ`。

## 数据库接入

App 启动时从部署环境注入的必填变量 `APP_DATABASE_URL` 读取 PostgreSQL 连接串，通过同一个连接池访问配置、平台事件及历史表。初始化表前查询目标库的 `pg_extension`，确认 `timescaledb` 已启用。缺少扩展时终止启动，并提示使用有权限的账号在目标库执行 `CREATE EXTENSION IF NOT EXISTS timescaledb;`。

连接池的建连和每次网络读写使用 `APP_REQUEST_TIMEOUT_MS`，默认 3000 毫秒。

## 配置库

`gateway_drafts` 按网关保存一份完整配置草稿，每次保存覆盖该网关的草稿。同一网关的草稿写入和发布在各自事务内锁定网关记录，使发布读取的草稿与后续写入、版本推进和草稿删除使用同一事务。

### gateways

| 项目 | `id` | `name` | `token_digest` | `version` | `report_interval` |
| --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | BYTEA | BIGINT | BIGINT |
| 约束 | 非空，主键 | | | | 正数，默认 1000 |
| 说明 | 网关 ID | 网关名称 | 接入凭据的 SHA-256 摘要 | 配置版本，未发布为 0，首次发布为 1，后续单调递增 | 普通采集上报间隔，单位为毫秒 |

### gateway_drafts

| 项目 | `gateway_id` | `config` |
| --- | --- | --- |
| 类型 | TEXT | JSONB |
| 约束 | 非空，主键，引用 `gateways.id` | 非空，合法 JSON |
| 说明 | 网关 ID | 完整草稿，独立于已发布配置 |

### devices

| 项目 | `id` | `gateway_id` | `version` | `remark` |
| --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | BIGINT | TEXT |
| 约束 | 非空，主键 | 非空，引用 `gateways.id` | | |
| 说明 | 设备 ID | 所属网关 ID | 最近一次影响该设备采集配置的网关发布版本 | 展示备注，未填写时保存空字符串 |

唯一约束为 `(gateway_id, id)`，供通信配置表引用。索引为 `(gateway_id, version)`。

### communications

| 项目 | `gateway_id` | `id` | `device_id` | `version` | `protocol` | `config` |
| --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | BIGINT | TEXT | JSONB |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空 | 非空 | | 非空，合法 JSON |
| 说明 | 所属网关 ID | 网关内唯一的通信配置 ID | 所属设备 ID | 最近一次影响该通信配置或其采集项的网关发布版本 | 通信协议 | 设备连接和会话参数 |

复合外键 `(gateway_id, device_id)` 引用 `devices(gateway_id, id)`，保证通信配置和设备属于同一网关。唯一约束 `(device_id, id)` 供 `collection_requests` 和 `collection_subscriptions` 关联所属通信配置。索引为 `(device_id, version)`。

### collection_requests

| 项目 | `device_id` | `communication_id` | `id` | `version` | `sampling_interval` | `config` |
| --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | BIGINT | BIGINT | JSONB |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空，联合主键 | 非空 | 非空，正数 | 非空，合法 JSON |
| 说明 | 所属设备 ID | 所属通信配置 ID | 请求 ID | 最近一次影响该请求或下属功能运行配置的网关发布版本 | 请求的采样间隔，单位为毫秒 | 请求的协议参数 |

复合外键 `(device_id, communication_id)` 引用 `communications(device_id, id)`。索引为 `(device_id, version)`。App 将请求组装到通信配置的 `requests[]`，其中 `config` 保存的协议参数与 `id`、`samplingInterval` 同级。

### request_properties

保存从轮询响应中取值的功能。

| 项目 | `device_id` | `id` | `communication_id` | `request_id` | `remark` | `unit` | `display_scale` | `transform_type` | `store_history` | `report_all_samples` | `priority_report` | `config` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | TEXT | TEXT | TEXT | DOUBLE PRECISION | TEXT | BOOLEAN | BOOLEAN | BOOLEAN | JSONB |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空 | 非空 | | | `NOT NULL DEFAULT 1`，取值范围为 `0` 至 `float64` 最大有限值 | `float32` 或 `float64` | `NOT NULL DEFAULT TRUE` | `NOT NULL DEFAULT FALSE` | `NOT NULL DEFAULT FALSE` | 非空，合法 JSON |
| 说明 | 所属设备 ID | 功能 ID | 所属通信配置 ID | 所属轮询请求 ID | 展示备注，未填写时保存空字符串 | 展示单位，未填写时保存空字符串 | 展示乘数 `displayScale`，按 `float64` 精度保存 | 数值类型 | App 是否保存收到的样点 | 网关是否上报全部样点 | 是否经重点流上报 | 从轮询响应取值的协议参数 |

复合外键 `(device_id, communication_id, request_id)` 引用 `collection_requests(device_id, communication_id, id)`。索引为 `(device_id, communication_id, request_id)`。App 按归属将功能组装到 `requests[].properties[]`。

### collection_subscriptions

每个由数据到达触发的采集功能直接保存为一条记录，适用于 MQTT 主题消息、OPC UA 节点通知和 TCP Server 接收的设备数据帧。

| 项目 | `device_id` | `id` | `communication_id` | `version` | `remark` | `unit` | `display_scale` | `transform_type` | `store_history` | `report_all_samples` | `priority_report` | `config` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | BIGINT | TEXT | TEXT | DOUBLE PRECISION | TEXT | BOOLEAN | BOOLEAN | BOOLEAN | JSONB |
| 约束 | 非空，联合主键 | 非空，联合主键 | 非空 | 非空 | | | `NOT NULL DEFAULT 1`，取值范围为 `0` 至 `float64` 最大有限值 | `float32` 或 `float64` | `NOT NULL DEFAULT TRUE` | `NOT NULL DEFAULT FALSE` | `NOT NULL DEFAULT FALSE` | 非空，合法 JSON |
| 说明 | 所属设备 ID | 功能 ID | 所属通信配置 ID | 最近一次影响该订阅功能运行配置的网关发布版本 | 展示备注，未填写时保存空字符串 | 展示单位，未填写时保存空字符串 | 展示乘数 `displayScale`，按 `float64` 精度保存 | 数值类型 | App 是否保存收到的样点 | 网关是否上报全部样点 | 是否经重点流上报 | MQTT 的主题、QoS 和取值规则，OPC UA 的节点和可选发布间隔，或 TCP Server 的帧内取值规则 |

复合外键 `(device_id, communication_id)` 引用 `communications(device_id, id)`。索引为 `(device_id, communication_id, version)`。App 按归属将订阅功能组装到通信配置的 `subscriptions[]`。

发布时在设备范围内校验 `request_properties` 和 `collection_subscriptions` 中的功能 ID 全部唯一，并在同一事务内保存归属变更。 [网关配置结构](structure/gateway-configuration.md#通信配置)

## 网关历史库

普通、重点及补传流的采集结果，以及实时和补传流的状态快照，分别写入以下超表。采集和快照时间使用各自的网关原始时间，写入前从 Unix 毫秒转换。按各表的时间分区配置保留策略，默认保留 7 天。

### sample_history

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `gateway_id`、`device_id`、`property_id` | TEXT | 网关、设备和功能标识。 |
| `collected_at` | TIMESTAMPTZ | 实际采集时间，作为分区时间。 |
| `version` | BIGINT | 采集时的网关生效配置版本。 |
| `value_float32`、`value_float64`、`code` | REAL、DOUBLE PRECISION、TEXT | 分别保存 float32 数值、float64 数值和采集错误码，三者只有一项非空。 |

主键为 `(gateway_id, device_id, collected_at, property_id)`。同一功能同毫秒收到多条样本时，以 App 最后收到的结果覆盖。查询按网关和设备筛选，以采集时间和功能 ID 升序分页。

### status_snapshot_history

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `gateway_id` | TEXT | 网关标识。 |
| `snapshot_at` | TIMESTAMPTZ | 快照生成时间，作为分区时间。 |
| `snapshot_id` | BIGINT | App 接收时分配的记录标识，用于同毫秒排序。 |
| `version` | BIGINT | 快照的网关生效配置版本，可为 0。 |
| `status` | JSONB | 完整的 `RuntimeStatus`。 |

主键为 `(gateway_id, snapshot_at, snapshot_id)`。同一网关生成时间、配置版本和状态内容都相同的快照仅保存一份。查询按网关筛选，以快照生成时间和记录标识升序分页。

## 事件库

TimescaleDB 超表 `events` 保存网关状态快照审计、网关诊断日志、App 通信事件、运行故障和管理操作。

### events

| 项目 | `event_id` | `type` | `gateway_id` | `device_id` | `property_id` | `occurred_at` | `received_at` | `details` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 类型 | TEXT | TEXT | TEXT | TEXT | TEXT | TIMESTAMPTZ | TIMESTAMPTZ | JSONB |
| 约束 | 非空，联合主键 | 非空 | 可空 | 可空 | 可空 | 非空，联合主键 | 非空 | 非空 |
| 说明 | 事件唯一标识 | [App 事件类型](structure/app-event.md#事件类型) | 关联网关 ID | 关联设备 ID | 关联功能 ID | 业务事实发生时间，作为分区时间 | App 接收或本地生成事件的时间 | 事件业务字段，网关状态包含 `version` 和完整 `status`，配置更改包含更改项 |

超表按 `occurred_at` 分区，主键为 `(occurred_at, event_id)`。事件查询按 `occurred_at`、`event_id` 排序，按 `type` 筛选时使用复合索引 `(type, occurred_at, event_id)`。

事件按 `occurred_at` 清理。`APP_EVENT_RETENTION_DAYS` 默认 7 天，`APP_EVENT_RECORD_LIMIT` 默认 100 万条。超过条数上限时按事件日期从最早一天开始清理，直至满足上限。
