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

  // 网关按上报周期发送普通采集批次。
  rpc ReportSamples(stream CollectionReportReq) returns (google.protobuf.Empty);

  // 网关发送重点采集批次，App 逐批返回接收回执。
  rpc ReportPrioritySamples(stream PrioritySampleReport) returns (stream PrioritySampleReceipt);

  // 网关发送 本地补传缓存中的待补传普通采集批次。
  rpc ReportHistoricalSamples(stream CollectionReportReq) returns (google.protobuf.Empty);

  // 网关发送当前及变化后的完整状态快照。
  rpc ReportStatusSnapshots(stream StatusReportReq) returns (google.protobuf.Empty);

  // 网关补传 本地补传缓存中的待发状态快照。
  rpc ReportHistoricalStatusSnapshots(stream StatusReportReq) returns (google.protobuf.Empty);

  // 网关实时发送诊断日志。
  rpc ReportDiagnosticLogs(stream DiagnosticLog) returns (google.protobuf.Empty);

  // App 主动查询网关当前运行快照。
  rpc SyncStatus(stream GatewayStatusMessage) returns (stream AppStatusMessage);
}
```

仅请求侧有 `stream` 是客户端流，仅响应侧有 `stream` 是服务端流。两侧都有 `stream` 是双向流，两侧都没有是 unary。 [Protobuf 服务定义规范](https://protobuf.dev/reference/protobuf/proto3-spec/#service-definition)

### 客户端流结束

网关调用 `CloseSend()` 时，grpc-go 在当前 RPC 上发送一个负载长度为 0、带 `END_STREAM` 标志的 HTTP/2 `DATA` 帧。这个帧只结束网关的发送方向，App 仍可在同一条流上返回结果。

App 按顺序读取前面的 Protobuf 消息，读到发送结束时 `Recv()` 返回 `io.EOF`。客户端流成功结束时，App 返回一次 `google.protobuf.Empty`，并在尾部元数据中携带 `grpc-status: 0`（`OK`）。网关通过接收这个最终结果确认 RPC 成功。

### 响应与状态码

unary 直接返回业务响应。服务端流连续返回版本通知。调用或流结束的结果使用 gRPC 状态。

运行状态查询的响应使用以下字段。

- `request_id`（非空 `string`）。请求标识，响应回显对应请求的值。
- `code`（`uint32`）。响应状态，使用 gRPC 状态码数值。

失败响应只携带 `request_id` 和 `code`。

- `0 OK` 处理成功。
- `13 INTERNAL` 内部处理失败。

以下 gRPC 示例使用 ProtoJSON，字段名为 camelCase，`uint64` 使用十进制字符串。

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
- `report_interval`（`uint32`）。普通采集上报间隔。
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
- `report_all_samples`（`bool`，可选）。为 `true` 时，上报每轮累积的各个时间戳的样点。默认 `false`，即每个功能每轮只上报最新样点。
- `priority_report`（`bool`，可选）。是否经重点流上报，默认 `false`。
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
                  "reportAllSamples": true,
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

### 上报普通采集批次

`ReportSamples` 使用客户端流。上报周期到期时，网关将普通样本按设备分组，发送非空的 [`CollectionReportReq`](structure/gateway-sample.md#采集数据上报结构)。App 顺序接收各批次，分发通过校验的批次，记录并丢弃格式校验失败的批次后继续接收。App 读到客户端发送结束后返回 `Empty`，确认流已读完。采集历史由 App 异步写入。网关等待流结束响应的时机见[停机排空](gateway.md#停机排空)。

### 上报重点采集批次

`ReportPrioritySamples` 使用双向流。网关按配置版本组织重点采集批次，当前轮次确认完成后立即发送已积压的下一轮数据。App 校验批次并确认该流仍有效，完成批次分发后发送回执。回执仅确认 App 已接收该批次。采集历史异步写入。

**请求 `PrioritySampleReport`**

- `batch_id`（非空 `string`）。由网关生成的批次标识，同一批次用同一标识匹配回执。
- `report`（`CollectionReportReq`）。[采集批次](structure/gateway-sample.md#采集数据上报结构)。

**响应 `PrioritySampleReceipt`**

- `batch_id`（非空 `string`）。回显 App 已接收的批次标识。

### 补传历史采集批次

`ReportHistoricalSamples` 使用客户端流。网关逐批发送本地补传缓存中的 [`CollectionReportReq`](structure/gateway-sample.md#采集数据上报结构)，保留原采集时间及配置版本。网关以 `Send()` 成功作为删除对应缓存条目的依据。App 沿用[普通采集批次的接收规则](#上报普通采集批次)，记录并丢弃格式校验失败的批次后继续接收，读到客户端发送结束后返回 `Empty`。

## 状态快照上报

`ReportStatusSnapshots` 使用客户端流。网关在流就绪时发送当前快照，并在状态变化节流后发送快照。App 在流结束时返回 RPC 结果。

**请求 `StatusReportReq`**。完整[网关状态快照](structure/gateway-snapshot.md)，时间戳为快照生成时间。

### 补传历史状态快照

`ReportHistoricalStatusSnapshots` 使用客户端流。网关按入队顺序逐份发送 本地补传缓存中的 `StatusReportReq`，保留原快照时间和配置版本，以 `Send()` 成功作为删除对应缓存条目的依据。App 将补传快照写入状态历史和快照审计，在流结束时返回 RPC 结果。

## 运行状态查询

`SyncStatus` 是查询网关当前运行状态的双向流。App 发送包含 `StatusReq` 的 `AppStatusMessage`，网关返回包含 `StatusResp` 的 `GatewayStatusMessage`。

**请求 `StatusReq`**

- `timestamp`（`uint64`，必填）。请求生成时间。

**响应 `StatusResp`（`OK`）**。消息体为完整[网关快照](structure/gateway-snapshot.md)，`timestamp` 为状态读取时间。

## 诊断日志上报

`ReportDiagnosticLogs` 使用客户端流，网关逐条实时发送日志，App 在流结束时返回 RPC 结果。

**请求 `DiagnosticLog`**

- `timestamp`（`uint64`，必填）。日志生成时间。
- `json_line`（非空 `string`）。单条 JSON Lines 日志正文。
