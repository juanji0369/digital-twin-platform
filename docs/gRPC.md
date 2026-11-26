# 网关与平台的 gRPC 通信

App 与网关使用 gRPC 和 Protobuf。时间戳使用 Unix 毫秒，时间间隔以毫秒计。

## 接入

网关通过 TLS 连接 App，在同一个 gRPC channel 上发起 unary 调用并建立各条流。

**请求元数据**

- `gateway-id`（`string`，必填）。登记的网关 ID。
- `gateway-token`（`string`，必填）。网关接入凭据。

App 在每次 RPC 开始时校验凭据并绑定网关身份。消息携带 `gateway_id` 时，其值须与该身份一致。

## RPC 一览

`GatewayService` 由 App 提供。网关发送 `rpc` 后第一组括号中的消息，App 发送 `returns` 中的消息。

```protobuf
service GatewayService {
  // 网关订阅发布版本变更通知。
  rpc WatchConfigVersion(google.protobuf.Empty) returns (stream ConfigVersionNotification);

  // 网关携带本地生效版本拉取全量或增量配置。
  rpc GetConfigDelta(ConfigReq) returns (ConfigResp);

  // 网关按上报周期向 App 发送采集批次。
  rpc ReportSamples(stream CollectionReportReq) returns (google.protobuf.Empty);

  // 网关上报运行快照，App 可主动查询当前运行快照。
  rpc SyncStatus(stream GatewayStatusMessage) returns (stream AppStatusMessage);

  // App 分页查询网关本地的采集历史和状态变动历史。
  rpc QueryHistory(stream GatewayHistoryMessage) returns (stream AppHistoryMessage);

  // App 列出或下载网关本地日志文件。
  rpc AccessLogFiles(stream GatewayLogMessage) returns (stream AppLogMessage);
}
```

仅请求侧有 `stream` 是客户端流，仅响应侧有 `stream` 是服务端流。两侧都有 `stream` 是双向流，两侧都没有是 unary。 [Protobuf 服务定义规范](https://protobuf.dev/reference/protobuf/proto3-spec/#service-definition)

### 响应与状态码

unary 直接返回业务响应。服务端流连续返回版本通知。客户端流逐批接收采集数据，网关结束发送后返回一次 RPC 结果。调用或流结束的结果使用 gRPC 状态。

双向流内的业务响应使用以下字段。

- `request_id`（非空 `string`）。请求标识，响应回显对应请求的值。
- `code`（`uint32`）。响应状态，使用 gRPC 状态码数值。

双向流使用 `oneof` 区分需要承载多种业务消息的消息体。失败响应只携带 `request_id` 和 `code`。

- `0 OK` 处理成功。
- `13 INTERNAL` 内部处理失败。

以下 gRPC 示例使用 ProtoJSON，字段名为 camelCase，`uint64` 使用十进制字符串。

### 分页响应

`HistoryResp` 和 `StatusHistoryResp` 共用分页字段。

- `timestamp`（`uint64`）。响应生成时间。
- `list`（数组）。当前页的记录。无匹配记录或页码超出范围时为空列表。
- `page`（`uint32`）。请求页码，从 1 开始。
- `page_size`（`uint32`）。每页最多返回的记录数。
- `total`（非负整数）。符合筛选条件的记录总数。

## 配置同步

### 通知最新发布版本

网关调用 `WatchConfigVersion` 建立服务端流。发布版本变化时，App 通过该流发送新版本号。

**请求**。消息体为 `google.protobuf.Empty`，目标网关由认证元数据确定。

**推送 `ConfigVersionNotification`**

- `timestamp`（`uint64`）。通知生成时间。
- `version`（`uint64`）。新发布版本。

### 拉取增量配置

`GetConfigDelta` 使用 unary。网关携带本地生效版本主动拉取连接、采集和上报所需的运行配置。同步时机见[网关配置应用](gateway.md#配置应用)。

**请求 `ConfigReq`**

- `gateway_id`（`string`，必填）。网关 ID。
- `timestamp`（`uint64`，必填）。请求生成时间。
- `version`（`uint64`，必填）。网关内存中的生效版本。无可用配置时为 `0`。

**响应 `ConfigResp`（`OK`）**

- `timestamp`（`uint64`）。响应生成时间。
- `base_version`（`uint64`）。请求中的本地版本。
- `version`（`uint64`）。App 当前发布版本，未发布时为 `0`。
- `report_interval`（`uint32`）。采集上报间隔。
- `ignore`（`string[]`）。保留完整本地配置的设备 ID。
- `devices`（`DeviceConfig[]`）。全量或待更新的设备。
  - `id`（`string`）。设备 ID。
  - `gateway_id`（`string`）。所属网关 ID。
  - `ignore_communication_ids`（`string[]`）。在该设备下保留完整本地配置的通信配置 ID。
  - `communication`（`CommunicationConfig[]`）。全量或待更新的通信配置。
    - `id`（`string`）。通信配置 ID。
    - `protocol`（`Protocol`）。`MODBUS_TCP`、`MQTT`、`OPC_UA`、`TCP`（TCP Server）或 `TCP_CLIENT`。
    - `config_json`（`string`）。完整的连接和会话参数，编码为 JSON 字符串。
    - `subscriptions`（`PropertyConfig[]`）。全量或待更新的接收型采集功能，适用于 MQTT、OPC UA 订阅和 TCP Server。
    - `ignore_subscription_ids`（`string[]`）。在该通信配置下保留完整本地配置的订阅功能 ID。
    - `requests`（`CollectionRequestConfig[]`）。全量或待更新的轮询请求。
      - `id`（`string`）。请求 ID，在该通信配置内唯一。
      - `sampling_interval`（`uint32`）。轮询间隔，单位为毫秒。
      - `config_json`（`string`）。[协议专用的请求参数](structure/gateway-configuration.md#协议参数)，编码为 JSON 字符串。OPC UA 轮询请求使用空 JSON 对象。
      - `properties`（`PropertyConfig[]`）。该请求下的完整功能列表。
    - `ignore_request_ids`（`string[]`）。在该通信配置下保留完整本地配置的轮询请求 ID。

**`PropertyConfig`**

- `id`（`string`）。功能 ID。
- `transform_type`（`TransformType`）。`FLOAT32` 或 `FLOAT64`，默认 `FLOAT32`。
- `store_history`（`bool`，可选）。是否保存采集历史，默认 `true`。
- `config_json`（`string`）。对应协议的功能参数，编码为 JSON 字符串。

**版本规则**

- 双方版本均为 `0` 时，`devices` 和 `ignore` 均为空，`report_interval` 为 `1000`。
- 请求版本为 `0` 且 App 已发布配置，或请求版本高于 App 当前版本时，返回全量配置，各层保留 ID 列表均为空。
- 双方版本相同且非零时，`devices` 为空，`ignore` 包含全部设备 ID。
- 请求版本低于 App 当前版本且非零时，设备和通信配置按各自的版本筛选。版本大于请求版本的对象返回完整设备字段或连接参数，其余仍存在的 ID 分别放入 `ignore` 或 `ignore_communication_ids`。
- 对返回的通信配置，版本大于请求版本的轮询请求连同下属功能放入 `requests`，其余仍存在的请求 ID 放入 `ignore_request_ids`。版本大于请求版本的订阅功能放入 `subscriptions`，其余仍存在的订阅功能 ID 放入 `ignore_subscription_ids`。

增量合并时，设备集合由 `devices` 和顶层 `ignore` 共同确定。更新设备的通信配置集合由 `communication` 和 `ignore_communication_ids` 共同确定。对返回的通信配置，轮询请求集合由 `requests` 和 `ignore_request_ids` 共同确定，订阅功能集合由 `subscriptions` 和 `ignore_subscription_ids` 共同确定。返回的请求和订阅功能整体替换同 ID 的本地项，保留 ID 沿用完整本地配置。本地存在但未列入相应集合的项删除。

以下响应将配置从版本 3 更新至 4。保留 `device_002` 和 `device_001` 的 TCP Client 配置。Modbus TCP 更新 `read-environment` 的采样间隔，保留 `read-status`，删除其余原有请求。OPC UA 更新 `motor-alarm` 的发布间隔，保留轮询请求 `read-motor` 和订阅功能 `motor-temperature`。MQTT 更新 `mqtt-temperature` 的取值路径，保留 `mqtt-humidity`。TCP Server 更新 `tcp-server-temperature` 的解码字节序，保留 `tcp-server-humidity`。

```json
{
  "timestamp": "1794355200000",
  "baseVersion": "3",
  "version": "4",
  "reportInterval": 1000,
  "ignore": ["device_002"],
  "devices": [
    {
      "id": "device_001",
      "gatewayId": "gateway_001",
      "ignoreCommunicationIds": ["TCP_CLIENT:192.168.1.102:9000"],
      "communication": [
        {
          "id": "MODBUS_TCP:192.168.1.100:502",
          "protocol": "MODBUS_TCP",
          "configJson": "{\"host\":\"192.168.1.100\",\"port\":502,\"timeout\":2000}",
          "requests": [
            {
              "id": "read-environment",
              "samplingInterval": 500,
              "configJson": "{\"slaveId\":1,\"functionCode\":3,\"startAddress\":10,\"quantity\":3}",
              "properties": [
                {
                  "id": "property_001",
                  "configJson": "{\"offset\":1,\"dataType\":\"float32\",\"byteOrder\":\"ABCD\",\"validRange\":{\"min\":-40,\"max\":125}}"
                },
                {
                  "id": "property_002",
                  "configJson": "{\"offset\":0,\"dataType\":\"uint16\",\"byteOrder\":\"AB\"}"
                }
              ]
            }
          ],
          "ignoreRequestIds": ["read-status"]
        },
        {
          "id": "OPC_UA:opc.tcp://192.168.1.101:4840",
          "protocol": "OPC_UA",
          "configJson": "{\"endpoint\":\"opc.tcp://192.168.1.101:4840\",\"timeout\":2000,\"sessionTimeout\":30000}",
          "ignoreRequestIds": ["read-motor"],
          "subscriptions": [
            {
              "id": "motor-alarm",
              "configJson": "{\"nodeId\":\"ns=2;s=Motor.Alarm\",\"publishingInterval\":1000}"
            }
          ],
          "ignoreSubscriptionIds": ["motor-temperature"]
        },
        {
          "id": "MQTT:tcp://192.168.1.103:1883:gateway_001",
          "protocol": "MQTT",
          "configJson": "{\"broker\":\"tcp://192.168.1.103:1883\",\"clientId\":\"gateway_001\",\"timeout\":2000}",
          "subscriptions": [
            {
              "id": "mqtt-temperature",
              "configJson": "{\"topic\":\"sensor/environment\",\"qos\":1,\"payloadType\":\"json\",\"valuePath\":\"$.values.temperature\"}"
            }
          ],
          "ignoreSubscriptionIds": ["mqtt-humidity"]
        },
        {
          "id": "TCP:192.168.1.104",
          "protocol": "TCP",
          "configJson": "{\"deviceIp\":\"192.168.1.104\",\"framing\":{\"mode\":\"fixedLength\",\"frameLength\":4,\"maxFrameLength\":4}}",
          "subscriptions": [
            {
              "id": "tcp-server-temperature",
              "configJson": "{\"byteFrom\":0,\"byteTo\":2,\"dataType\":\"uint16\",\"byteOrder\":\"BA\"}"
            }
          ],
          "ignoreSubscriptionIds": ["tcp-server-humidity"]
        }
      ]
    }
  ]
}
```

## 采集上报

### 上报采集批次

`ReportSamples` 使用独立的客户端流。上报周期到期时，网关将待上报样本按设备分组，发送一条 `CollectionReportReq`。空批次跳过。

**请求 `CollectionReportReq`**。消息体见[采集数据上报结构](structure/gateway-sample.md#采集数据上报结构)。

**响应**。网关结束发送后，App 返回一次 RPC 结果。成功响应为 `google.protobuf.Empty`。

## 状态消息

`SyncStatus` 是上报运行快照和查询当前运行状态共用的双向流。

- 网关发送 `GatewayStatusMessage`，其 `oneof` 按消息选用 `StatusReportReq` 或 `StatusResp`。
- App 通过 `AppStatusMessage` 发送 `StatusReq`。

### 上报运行快照

网关向 App 上报当前运行状态，`timestamp` 为所发送快照的生成时间。

**请求 `StatusReportReq`**。消息体为完整[网关快照](structure/gateway-snapshot.md)。

### 查询运行状态

App 通过目标网关的流读取当前运行状态。

**请求 `StatusReq`**

- `timestamp`（`uint64`，必填）。请求生成时间。

**响应 `StatusResp`（`OK`）**。消息体为完整[网关快照](structure/gateway-snapshot.md)，`timestamp` 为状态读取时间。

## 历史查询

`QueryHistory` 是采集历史和状态变动历史共用的双向流。

- App 发送 `AppHistoryMessage`，其 `oneof` 按查询类型选用 `HistoryReq` 或 `StatusHistoryReq`。
- 网关发送 `GatewayHistoryMessage`，其 `oneof` 按查询类型选用 `HistoryResp` 或 `StatusHistoryResp`。
- 两类查询使用同一流上的 `request_id` 配对。请求 ID 在该流的未完成请求中唯一。

### 查询采集历史

App 按设备查询网关本地已提交的采集记录。结果按采集时间和功能 ID 排序，同一功能在同一毫秒只保留最后接收的结果。

**请求 `HistoryReq`**

- `device_id`（`string`，必填）。设备 ID。
- `property_ids`（`string[]`，可选）。功能 ID 列表。为空时查询该设备的全部功能。
- `from`（`uint64`，必填）。采集时间起点，包含。
- `to`（`uint64`，必填）。采集时间终点，排除，须大于 `from`。
- `page`（`uint32`，必填）。页码，从 1 开始。
- `page_size`（`uint32`，必填）。每页记录数，范围为 1–1000。
- `timestamp`（`uint64`，必填）。请求生成时间。

**响应 `HistoryResp`（`OK`）**。回显 `request_id`，响应体采用[分页响应](#分页响应)，`list` 为 [`Sample[]`](structure/gateway-sample.md#采集数据结构)，保留每条结果原有的采集时间。

### 查询状态变动历史

App 查询网关本地已提交的历史快照。结果按状态变更触发时间和本地记录 ID 排序。

**请求 `StatusHistoryReq`**

- `from`（`uint64`，必填）。状态变更时间起点，包含。
- `to`（`uint64`，必填）。状态变更时间终点，排除，须大于 `from`。
- `page`（`uint32`，必填）。页码，从 1 开始。
- `page_size`（`uint32`，必填）。每页记录数，范围为 1–1000。
- `timestamp`（`uint64`，必填）。请求生成时间。

**响应 `StatusHistoryResp`（`OK`）**。回显 `request_id`，响应体采用[分页响应](#分页响应)，`list` 为[网关快照](structure/gateway-snapshot.md)列表，每份快照的 `timestamp` 为状态变更触发时间。

## 日志文件

网关建立 `AccessLogFiles` 双向流。App 通过 `AppLogMessage` 发送 `ListLogFilesReq` 或 `LogFileReq`，网关通过 `GatewayLogMessage` 返回 `ListLogFilesResp` 或 `LogFileResp`。请求 ID 在当前流的未完成请求中唯一，响应回显对应的 ID。

### 列出日志文件

返回当前日志和现存轮转文件。当前日志排在首位，轮转文件按轮转时间从新到旧排列。

**请求 `ListLogFilesReq`**。业务消息体为空。

**响应 `ListLogFilesResp`（`OK`）**。

- `list`（`LogFileInfo[]`）。每项包含 `file_name`（`string`）和 `size`（`uint64`，字节数）。没有文件时为空列表。

**错误响应**

- `13 INTERNAL` 读取日志文件列表失败。

### 下载日志文件

网关按文件顺序分块返回指定文件。

**请求 `LogFileReq`**

- `file_name`（`string`，可选）。日志文件名。省略时下载 `gateway.jsonl`。

**响应 `LogFileResp`（`OK`）**。每条响应回显 `request_id`，通过 `oneof` 依次发送文件信息和内容块。

- `file`（`LogFileInfo`）。首条响应，大小以打开文件时为准。
- `chunk`（`bytes`）。后续响应每条最多 64 KiB。累计字节数达到 `size` 即完成，空文件只返回文件信息。

**错误响应**

- `3 INVALID_ARGUMENT` 文件名不合法。
- `5 NOT_FOUND` 日志文件不存在或已被清理。
- `13 INTERNAL` 文件打开或读取失败。
