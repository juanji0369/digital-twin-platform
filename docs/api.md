# 中心平台浏览器接口

HTTP 业务消息和 WebSocket 消息使用 JSON。时间戳使用 Unix 毫秒。

## HTTP

### 媒体类型与响应

HTTP JSON 消息的媒体类型为 `application/json`。下载接口的成功响应使用文件流。

成功响应包含 `code` 和 `data`。以下为删除网关成功的响应示例。

```json
{
  "code": 200,
  "data": {}
}
```

失败响应包含状态码和错误说明。`code` 与 HTTP 状态码一致。

```json
{
  "code": 400,
  "message": "参数无效"
}
```

### HTTP 状态码

- `200` 请求成功
- `400` 参数、字段或配置无效
- `401` 登录凭据错误，或管理接口的登录 Cookie 缺失、无效或过期
- `403` 来源不受信任
- `404` 请求的资源不存在
- `409` 网关 ID 重复或发布时无草稿
- `429` 处理资源不足
- `500` 服务端处理失败
- `503` 网关离线或暂不可用
- `504` 等待网关超时

### 分页响应

分页接口的响应 `data` 包含以下字段。

- `list`（数组）。当前页记录。没有匹配记录或请求的页码超出范围时为 `[]`。
- `page`（`integer`）。请求页码，从 1 开始。
- `pageSize`（`integer`）。每页最多返回的记录数。
- `total`（`integer`）。符合查询条件的记录总数。

以下是采集历史第一页的响应示例。

```json
{
  "code": 200,
  "data": {
    "list": [],
    "page": 1,
    "pageSize": 1,
    "total": 2
  }
}
```

### 管理端认证

#### 登录

`POST /api/management/login`。校验管理员账号和密码。

**请求**

- 请求体字段 `username`（`string`，必填）。管理员账号。
- 请求体字段 `password`（`string`，必填）。管理员密码。

**响应 `200 OK`**。`data` 为 `{}`。响应头 `Set-Cookie` 将签名后的 JWT 写入 `admin_token`，属性为 `Path=/api`、`HttpOnly`、`Secure`、`SameSite=Lax`，有效期与 JWT 一致。

**错误响应**

- `401` 账号或密码错误。

#### 检查登录状态

`GET /api/management/session`。返回当前登录的管理员账号。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。

**响应 `200 OK`**。`data.username`（`string`）为当前管理员账号。

#### 退出登录

`POST /api/management/logout`。清除当前浏览器的管理员登录 Cookie。

**请求**。请求体为空。

**响应 `200 OK`**。`data` 为 `{}`。响应头 `Set-Cookie` 使用与登录时相同的名称及属性，将 `admin_token` 的 `Max-Age` 设为 `0`。

### 网关登记

#### 列出网关

`GET /api/gateways`。分页返回 App 内存中的网关状态摘要，按网关 ID 升序排列。摘要由网关上报和 gRPC 流状态更新。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 查询参数 `page`（`integer`，可选）。页码，从 1 开始，默认 1。
- 查询参数 `pageSize`（`integer`，必填）。每页记录数，范围为 1–1000。
- 查询参数 `keyword`（`string`，可选）。匹配网关名称或 ID 中包含的文本。

**响应 `200 OK`**。采用[分页响应](#分页响应)，`data.list` 每项为[网关状态摘要](structure/gateway-snapshot.md#网关状态app推送前端结构)。

#### 创建网关

`POST /api/gateways`。登记网关并返回接入凭据。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 请求体字段 `gatewayId`（`string`，必填）。1–64 字符。首字符为字母或数字，其余允许字母、数字、下划线和连字符。
- 请求体字段 `name`（`string`，可选）。初始网关名称。

**响应 `200 OK`**。以下字段位于 `data`。

- `gatewayId`（`string`）。网关 ID。
- `name`（`string`）。网关名称。
- `token`（`string`）。接入凭据。

**错误响应**

- `409` 网关 ID 已登记。

#### 轮换网关凭据

`POST /api/gateways/{gatewayId}/token`。签发新凭据。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `gatewayId`（`string`）。网关 ID。
- `token`（`string`）。新接入凭据。

**错误响应**

- `404` 网关 ID 未找到。

#### 删除网关

`DELETE /api/gateways/{gatewayId}`。删除指定网关登记。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。`data` 为 `{}`。

**错误响应**

- `404` 网关 ID 未找到。

### 配置

请求体和响应中的 `GatewayConfiguration` 见[网关配置结构](structure/gateway-configuration.md)。

#### 读取发布配置

`GET /api/gateway/{gatewayId}/config`。读取平台当前发布的配置。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `version`（`integer`）。平台发布版本。
- `config`（`GatewayConfiguration`）。完整网关配置。

#### 读取配置草稿

`GET /api/gateway/{gatewayId}/config/draft`。读取已保存的草稿。无草稿时返回发布配置，`hasDraft` 为 `false`。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `version`（`integer`）。平台发布版本。
- `config`（`GatewayConfiguration`）。完整网关配置。
- `hasDraft`（`boolean`）。是否存在已保存的草稿。

#### 保存配置草稿

`PUT /api/gateway/{gatewayId}/config/draft`。用请求中的完整配置覆盖该网关的草稿。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。
- 请求体为 `GatewayConfiguration`。已有的设备、通信配置、采集请求和功能 ID 必填。

**响应 `200 OK`**。以下字段位于 `data`。

- `version`（`integer`）。平台发布版本。
- `hasDraft`（`boolean`）。是否存在已保存的草稿。

**错误响应**

- `404` 网关未找到。

#### 删除配置草稿

`DELETE /api/gateway/{gatewayId}/config/draft`。删除草稿并返回当前发布配置。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `version`（`integer`）。平台发布版本。
- `config`（`GatewayConfiguration`）。完整网关配置。
- `hasDraft`（`boolean`）。固定为 `false`。

**错误响应**

- `404` 网关未找到。

#### 发布配置

`POST /api/gateway/{gatewayId}/config/publish`。发布当前已保存的草稿。每台设备至少有一个通信配置，每个通信配置至少有一个功能，每条轮询请求至少有一个功能。成功后清除该网关的草稿，此时读取草稿返回已发布配置，`hasDraft` 为 `false`。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `version`（`integer`）。平台发布版本。

**错误响应**

- `400` 配置校验失败，草稿可继续编辑。
- `404` 网关未找到。
- `409` 该网关没有已保存的草稿。

### 网关查询

App 通过 `SyncStatus` 双向流代理运行状态查询，通过 `QueryHistory` 双向流代理两类历史查询。 [gRPC 接口](gRPC.md#rpc-一览)

App 解析网关的 gRPC Protobuf 消息，将返回给浏览器的网关快照转换为 camelCase JSON。

#### 查询网关运行状态

`GET /api/gateway/{gatewayId}/status`。通过 `StatusReq` 读取网关当前运行快照。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。`data` 为 App 从 `StatusResp` 取得的[网关快照](structure/gateway-snapshot.md)，顶层字段为 `gatewayId`、`timestamp`、`version` 和 `status`。

**错误响应**

- `503` 网关离线或暂不可用。
- `504` 等待网关超时。

#### 查询状态变动历史

`GET /api/gateway/{gatewayId}/status-history`。通过 `StatusHistoryReq` 查询网关本地保存的历史快照。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。
- 查询参数 `from`（`integer`，必填）。状态变更时间起点，包含。
- 查询参数 `to`（`integer`，必填）。状态变更时间终点，排除。须大于 `from`。
- 查询参数 `page`（`integer`，可选）。页码，从 1 开始，默认 1。
- 查询参数 `pageSize`（`integer`，必填）。每页记录数，范围为 1–1000。

**响应 `200 OK`**。采用[分页响应](#分页响应)，`data.list` 为[网关快照](structure/gateway-snapshot.md)列表，每项与运行状态接口的 `data` 结构一致。

**错误响应**

- `503` 网关离线或暂不可用。
- `504` 等待网关超时。

#### 查询采集历史

`GET /api/gateway/{gatewayId}/history`。通过 `HistoryReq` 按设备查询网关本地采集记录，结果按采集时间和功能 ID 排序。同一功能在同一毫秒内只返回最后收到的采集结果。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。
- 查询参数 `deviceId`（`string`，必填）。设备 ID。
- 查询参数 `propertyId`（`string[]`，可选）。每项使用同名参数，例如 `propertyId=p1&propertyId=p2`。省略时查询该设备的全部功能。
- 查询参数 `from`（`integer`，必填）。采集时间起点，包含。
- 查询参数 `to`（`integer`，必填）。采集时间终点，排除。须大于 `from`。
- 查询参数 `page`（`integer`，可选）。页码，从 1 开始，默认 1。
- 查询参数 `pageSize`（`integer`，必填）。每页记录数，范围为 1–1000。

**响应 `200 OK`**。采用[分页响应](#分页响应)，`data.list` 为 [`Sample[]`](structure/gateway-sample.md#采集数据结构)。

查询示例

`GET /api/gateway/gateway_001/history?deviceId=device_001&propertyId=property_001&from=1794355200000&to=1794358800000&page=1&pageSize=1`

**错误响应**

- `503` 网关离线或暂不可用。
- `504` 等待网关超时。

#### 列出网关日志文件

`GET /api/gateway/{gatewayId}/logs/files`。返回当前日志文件和现存轮转文件。当前文件排在首位，轮转文件按轮转时间从新到旧排列。 [gRPC 日志文件列表](gRPC.md#列出日志文件)

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。`data.list` 返回所有可下载文件，没有文件时为 `[]`。每项包含 `fileName`（`string`）和 `size`（`integer`，字节数）。

```json
{
  "code": 200,
  "data": {
    "list": [
      { "fileName": "gateway.jsonl", "size": 2048 },
      { "fileName": "gateway-2026-11-20T00-00-00.000-time.jsonl", "size": 5120 }
    ]
  }
}
```

**错误响应**

- `404` 网关不存在。
- `500` 读取日志文件列表失败。
- `503` 网关离线或日志文件流不可用。
- `504` 等待网关超时。

#### 下载网关日志

`GET /api/gateway/{gatewayId}/logs`。通过 [AccessLogFiles](gRPC.md#下载日志文件)下载一份网关日志文件。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。
- 查询参数 `fileName`（`string`，可选）。指定[日志文件列表](#列出网关日志文件)中的文件名，省略时下载当前的 `gateway.jsonl`。

**响应 `200 OK`**。`Content-Type` 为 `application/octet-stream`，`Content-Disposition` 声明下载文件名，`Content-Length` 为文件字节数。响应体为文件原始内容。传输中途失败时中断响应。

**错误响应**

- `400` 文件名不合法。
- `404` 网关或日志文件不存在。
- `500` 读取日志失败。
- `503` 网关离线或下载流不可用。
- `504` 等待网关超时。

### App 业务事件

#### 查询业务事件

`GET /api/events`。从 App 事件库按时间范围查询业务事件，按事件发生时间和事件 ID 排序。

**请求**

- Cookie `admin_token`（必填）。管理员登录凭据。
- 查询参数 `type`（`string`，可选）。按事件类型筛选。
- 查询参数 `from`（`integer`，必填）。事件发生时间起点，包含。
- 查询参数 `to`（`integer`，必填）。事件发生时间终点，排除。须大于 `from`。
- 查询参数 `page`（`integer`，可选）。页码，从 1 开始，默认 1。
- 查询参数 `pageSize`（`integer`，必填）。每页记录数，范围为 1–1000。

**响应 `200 OK`**。采用[分页响应](#分页响应)，`data.list` 为 [`EventRecord[]`](structure/app-event.md)。

### 大屏功能目录

#### 列出可订阅功能

`GET /api/dashboard/gateways/{gatewayId}/properties`。按设备列出网关已发布的采集功能，供大屏配置曲线。

**请求**

- 路径参数 `gatewayId`（`string`，必填）。目标网关 ID。

**响应 `200 OK`**。以下字段位于 `data`。

- `devices`（数组）。已有可订阅功能的设备列表，未发布配置或无可订阅功能时为 `[]`。
  - `deviceId`（`string`）。设备 ID。
  - `name`（`string`）。设备的展示备注，未填写时使用 `deviceId`。
  - `properties`（数组）。该设备下各通信配置的采集功能。
    - `propertyId`（`string`）。功能 ID。
    - `name`（`string`）。功能的展示备注，未填写时使用 `propertyId`。

**错误响应**

- `404` 网关未登记。

## WebSocket 实时推送

### 连接握手

浏览器通过同源 `wss` 连接 `/api/ws`，握手请求为 `GET /api/ws`。HTTP/1.1 握手成功返回 `101 Switching Protocols`。 [RFC 6455 §4](https://www.rfc-editor.org/rfc/rfc6455.html#section-4)

### 消息格式

客户端发送采集订阅，服务端推送网关登记、删除、采集批次和运行快照。每条 JSON 文本消息包含 `type`（`string`）和 `data`。客户端订阅消息的 `data` 为数组。服务端推送消息的 `data` 为对象。

### 客户端发送

#### 设置采集订阅（setSampleSubscriptions）

每次发送当前连接的完整采集订阅列表。App 用新列表整体替换已有订阅，移除的网关或功能随即取消订阅，发送空数组取消全部采集订阅。App 在设置订阅时读取各订阅项的已发布展示乘数。网关配置版本变化后，App 自动重新订阅该网关已选的功能并读取最新乘数。后续匹配的上报使用当前订阅读取的乘数生成推送值。

- `data`（数组，必填）。按网关分组的完整订阅列表。
  - `gatewayId`（非空 `string`，必填）。网关 ID。
  - `devices`（非空数组，必填）。该网关下的订阅设备列表。
    - `deviceId`（非空 `string`，必填）。设备 ID。
    - `properties`（非空 `string[]`，必填）。该设备下的功能 ID 列表，每项为非空字符串。

```json
{
  "type": "setSampleSubscriptions",
  "data": [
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

### 服务端发送

#### 网关运行快照（snapshot）

连接建立时，App 逐条发送当前登记网关的状态摘要。新网关登记成功后，App 向所有已连接客户端推送该网关的初始摘要，连接及存储状态为 `unknown`，各项计数为 0。网关状态摘要更新时，App 向所有连接推送该网关的新摘要。客户端按 `gatewayId` 更新或新增网关项。消息字段和示例见[网关状态app推送前端结构](structure/gateway-snapshot.md#网关状态app推送前端结构)。

#### 网关登记（gatewayCreated）

网关登记成功后推送。

```json
{
  "type": "gatewayCreated",
  "gatewayId": "gateway_001",
  "data": {}
}
```

#### 网关删除（gatewayDeleted）

网关删除成功后推送。客户端移除该网关及其缓存数据。

```json
{
  "type": "gatewayDeleted",
  "gatewayId": "gateway_001",
  "data": {}
}
```

#### 采集上报（samplesReported）

`data` 包含网关上报批次的 `timestamp` 和当前连接订阅的 `samples` 数组。每条推送样本包含所属设备的 `deviceId`、功能的 `propertyId` 和[上报结果字段](structure/gateway-sample.md#采集数据上报结构)。其中 `value` 为 App 使用当前订阅的展示乘数计算的[展示值](app.md#展示值处理)。无匹配样本时跳过推送。

```json
{
  "type": "samplesReported",
  "gatewayId": "gateway_001",
  "data": {
    "timestamp": 1794355200100,
    "samples": [
      {
        "deviceId": "device_001",
        "propertyId": "property_001",
        "value": 0
      }
    ]
  }
}
```
