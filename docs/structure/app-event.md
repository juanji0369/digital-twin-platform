# App 事件结构

`EventRecord` 记录 App 中发生的业务事件，包括修改草稿、发布配置等用户操作，以及处理 API 请求、接收网关消息时产生的事件。时间戳使用 Unix 毫秒。

- `eventId`（`string`）。事件唯一标识。
- `type`（`string`）。取值见[事件类型](#事件类型)，按完整值查询筛选。
- `gatewayId`（`string | null`）。关联的网关 ID，无关联时为 `null`。
- `deviceId`（`string | null`）。关联的设备 ID，无关联时为 `null`。
- `propertyId`（`string | null`）。关联的功能 ID，无关联时为 `null`。
- `occurredAt`（`integer`）。事件发生时间。网关状态事件取快照生成时间。
- `receivedAt`（`integer`）。App 接收消息或生成事件的时间。
- `details`（`object`）。字段由 `type` 决定。各事件小节中的 JSON 为该类型的 details 示例。

## 事件类型

### HTTP API

请求和响应通过同一个 requestId 关联。

#### api.req

```json
{
  "requestId": "http_001",
  "method": "GET",
  "path": "/api/gateways"
}
```

#### api.resp

```json
{
  "requestId": "http_001",
  "statusCode": 200
}
```

### gRPC

双向流业务事件的 requestId 对应 [gRPC 消息](../gRPC.md#响应与状态码)中的 request_id。响应事件的 code 使用 gRPC 状态码名称，失败时记录 code 及该交互携带的 requestId。状态上报使用 camelCase 的[网关运行状态](gateway-snapshot.md#runtimestatus)。采集历史查询的目标设备见事件外层 deviceId。

#### gRPC.Connect

```json
{
  "streamId": "stream_001",
  "rpc": "SyncStatus"
}
```

#### gRPC.Disconnect

```json
{
  "streamId": "stream_001",
  "rpc": "SyncStatus",
  "code": "OK"
}
```

#### gRPC.ConfigReq

```json
{
  "version": 3
}
```

#### gRPC.ConfigResp

```json
{
  "code": "OK",
  "baseVersion": 3,
  "version": 4
}
```

#### gRPC.CollectionReportReq

```json
{
  "timestamp": 1794355200100,
  "version": 4,
  "sampleCount": 1
}
```

#### gRPC.StatusReportReq

```json
{
  "version": 4,
  "status": {
    "deviceTotal": 1,
    "connectionTotal": 1,
    "propertyTotal": 1,
    "connectionIssues": [],
    "storage": {
      "configDatabase": "OK",
      "collectionDatabase": "OK",
      "logFile": "OK"
    }
  }
}
```

#### gRPC.ConfigVersionNotification

```json
{
  "version": 4
}
```

#### gRPC.StatusReq

```json
{
  "requestId": "req_005"
}
```

#### gRPC.StatusResp

```json
{
  "requestId": "req_005",
  "code": "OK",
  "version": 4
}
```

#### gRPC.HistoryReq

```json
{
  "requestId": "req_006",
  "propertyIds": [
    "property_001"
  ],
  "from": 1794355200000,
  "to": 1794358800000,
  "page": 1,
  "pageSize": 20
}
```

#### gRPC.HistoryResp

```json
{
  "requestId": "req_006",
  "code": "OK",
  "page": 1,
  "pageSize": 20,
  "recordCount": 8,
  "total": 8
}
```

#### gRPC.StatusHistoryReq

```json
{
  "requestId": "req_007",
  "from": 1794355200000,
  "to": 1794358800000,
  "page": 1,
  "pageSize": 20
}
```

#### gRPC.StatusHistoryResp

```json
{
  "requestId": "req_007",
  "code": "OK",
  "page": 1,
  "pageSize": 20,
  "recordCount": 2,
  "total": 2
}
```

#### gRPC.ListLogFilesReq

```json
{
  "requestId": "req_011"
}
```

#### gRPC.ListLogFilesResp

```json
{
  "requestId": "req_011",
  "code": "OK",
  "fileCount": 2
}
```

#### gRPC.LogFileReq

```json
{
  "requestId": "req_010",
  "fileName": "gateway.jsonl"
}
```

#### gRPC.LogFileResp

每次下载结束时记录一次结果。字段 `size` 为已传输字节数。

```json
{
  "requestId": "req_010",
  "code": "OK",
  "fileName": "gateway.jsonl",
  "size": 2048
}
```

### WebSocket

消息事件按连接记录。事件类型在[消息 type](../api.md#websocket-实时推送)前加 ws.。单网关消息的网关 ID 记录在事件外层 gatewayId。

断连时 closeCode 不可用则填 null，有关闭码时为整数。

#### ws.connect

```json
{
  "connectionId": "ws_001"
}
```

#### ws.disconnect

```json
{
  "connectionId": "ws_001",
  "closeCode": null
}
```

#### ws.error

记录 WebSocket 连接的传输错误。

```json
{
  "connectionId": "ws_001",
  "message": "发送消息失败"
}
```

#### ws.snapshot

记录向连接推送网关状态摘要。

```json
{
  "connectionId": "ws_001"
}
```

#### ws.gatewayCreated

```json
{
  "connectionId": "ws_001"
}
```

#### ws.gatewayDeleted

```json
{
  "connectionId": "ws_001"
}
```

#### ws.setSampleSubscriptions

subscriptions 记录客户端提交的完整订阅列表，取自 setSampleSubscriptions 的 data。事件外层 gatewayId 为 null。

```json
{
  "connectionId": "ws_001",
  "subscriptions": [
    {
      "gatewayId": "gateway_001",
      "devices": [
        {
          "deviceId": "device_001",
          "properties": ["property_001", "property_002"]
        }
      ]
    }
  ]
}
```

#### ws.samplesReported

timestamp 沿用采集批次生成时间。sampleCount 为该连接实际推送的样本条数。

```json
{
  "connectionId": "ws_001",
  "timestamp": 1794355200100,
  "sampleCount": 1
}
```

### 管理操作

凭据轮换和删除事件通过外层 gatewayId 标识操作对象。发布事件的 changedPaths 记录变更的配置字段路径。

#### gateway.create

```json
{
  "name": "一号网关"
}
```

#### gateway.rotateToken

```json
{}
```

#### gateway.delete

```json
{}
```

#### config.publish

```json
{
  "version": 4,
  "changedPaths": [
    "name"
  ]
}
```

### App 运行故障

#### runtime.gatewaySendError

```json
{
  "requestId": "req_008",
  "messageType": "StatusReq",
  "message": "发送失败"
}
```

#### runtime.gatewayTimeout

```json
{
  "requestId": "req_009",
  "messageType": "HistoryReq",
  "timeoutMs": 3000
}
```

#### runtime.storageError

```json
{
  "database": "configuration.sqlite",
  "operation": "write",
  "message": "配置写入失败"
}
```

#### runtime.internalError

```json
{
  "operation": "updateRuntimeView",
  "message": "运行视图更新失败"
}
```

## 完整示例

网关状态上报事件。

```json
{
  "eventId": "event_001",
  "type": "gRPC.StatusReportReq",
  "gatewayId": "gateway_001",
  "deviceId": null,
  "propertyId": null,
  "occurredAt": 1794355200000,
  "receivedAt": 1794355200040,
  "details": {
    "version": 4,
    "status": {
      "deviceTotal": 1,
      "connectionTotal": 1,
      "propertyTotal": 1,
      "connectionIssues": [],
      "storage": {
        "configDatabase": "OK",
        "collectionDatabase": "OK",
        "logFile": "OK"
      }
    }
  }
}
```

[App 事件表](../app-database.md#事件库)
