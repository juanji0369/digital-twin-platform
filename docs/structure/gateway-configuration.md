# 网关配置结构

字段标注适用于完整配置。保存草稿时可暂缺部分参数，已有设备、通信配置和功能须携带原 ID。「必填性未规定」表示现有协议文档未定义该字段能否省略。

## 网关

- `gatewayId`（`string`，必填）。网关 ID。
- `name`（`string`，必填）。网关名称，去除首尾空白后为 1–100 字符。
- `reportInterval`（`integer`，可选）。上报间隔，单位为毫秒，默认 1000。
- `devices`（`Device[]`，必填）。完整设备列表，可以为空。

## 设备

- `id`（`string`，必填）。设备 ID，平台内唯一。
- `remark`（`string`，可选）。展示备注。
- `communication`（`object[]`，必填）。设备的通信配置。

## 通信配置

- `id`（`string`，必填）。通信配置 ID，网关内唯一，由 `protocol` 决定。
  - `protocol` 为 `TCP`（TCP Server）时，填写 `devicePort` 使用 `TCP:${deviceIp}:${devicePort}`，省略端口使用 `TCP:${deviceIp}`。
  - `protocol` 为 `TCP_CLIENT` 时，使用 `TCP_CLIENT:${host}:${port}`。
  - `protocol`为`MODBUS_TCP`：`MODBUS_TCP:${MODBUS_TCP.host}:${MODBUS_TCP.port}`
  - `protocol`为`MQTT`：`MQTT:${MQTT.broker}:${MQTT.clientId}`
  - `protocol`为`OPC_UA`：`OPC_UA:${OPC_UA.endpoint}`
  - TCP Server 和 TCP Client 的通信 ID 包含 IPv6 地址及端口时，用方括号包住地址，如 `TCP:[2001:db8::1]:5000`。
- `protocol`（`string`，必填）。`MODBUS_TCP`、`MQTT`、`OPC_UA`、`TCP`（TCP Server）或 `TCP_CLIENT`。
- `config`（`object`，必填）。字段由 `protocol` 决定。
- `properties`（`object[]`，必填）。通过该通信配置采集的功能。

## 功能

- `id`（`string`，必填）。非空功能 ID，在所属设备内唯一。前端随机生成新 ID，在同一设备内迁移通信配置时沿用原 ID。
- `remark`（`string`，可选）。展示备注。
- `unit`（`string`，可选）。展示单位。
- `displayScale`（`float64`，可选，默认 `1`）。展示乘数，使用有限非负的 JSON 数字。App 仅在通过 WebSocket 推送 `samplesReported` 时，将网关提供的 `value` 乘以此值。[展示值处理](../app.md#展示值处理)
- `samplingInterval`（`uint32`，条件必填）。按功能轮询时必填，单位为毫秒，必须为正数。TCP Client 使用所属请求的采样间隔。订阅和 TCP Server 功能可省略。
- `transformType`（`string`，可选）。`float32` 或 `float64`，默认 `float32`。
- `storeHistory`（`boolean`，可选）。是否保存采集历史，默认 `true`。
- `config`（`object`，必填）。字段由所属通信配置的协议决定。

## 协议参数

### `MODBUS_TCP`

**通信 `config`**

- `host`（`string`，必填）。设备地址。
- `port`（`integer`，必填）。设备端口。
- `timeout`（正数毫秒，必填）。连接与响应分别计时。
- `idleTimeout`（正数毫秒，可选，默认 30000）。达到该空闲时长后关闭连接。

**功能 `config`**

- `slaveId`（`integer`，必填）。目标从站。一个连接下的功能可以使用不同的从站。
- `functionCode`（`integer`，必填）。读取功能码。
- `address`（`integer`，必填）。从零开始的寄存器地址。
- `dataType`（`string`，必填）。寄存器数据类型，包括 `int16`、`uint16`、`int32`、`uint32` 和 `float32`。
- `byteOrder`（`string`，必填）。16 位取 `AB` 或 `BA`。32 位取 `ABCD`、`BADC`、`CDAB` 或 `DCBA`，字母表示收到的字节位置。
- `validRange`（`object`，可选）。[数值范围](#数值范围)。

发布时校验支持的功能码、地址和类型。

### `MQTT`

**通信 `config`**

- `broker`（非空 `string`，必填）。包含协议、主机及 1–65535 的端口。同一网关内的 broker 端点须唯一。
- `clientId`（非空 `string`，必填）。同一 broker 上使用独立的客户端标识。
- `username`、`password`（`string`，可选）。按 broker 的认证要求填写。
- `timeout`（正数毫秒，必填性未规定）。连接等待超时。
- `keepaliveTimeMs`（正数毫秒，可选，默认 10000）。保活间隔，须为整秒。
- `tls`（`object`，可选）。CA、客户端证书及私钥配置。

**功能 `config`**

- `topic`（非空 `string`，必填）。订阅主题过滤器。
- `qos`（`integer`，可选，默认 0）。取 0、1 或 2。
- `payloadType`（`string`，必填）。`json` 或 `bytes`。
- `valuePath`（`string`，条件必填）。`json` 载荷须填写指向单个数值的 JSONPath。
- `byteFrom`、`byteTo`、`dataType`、`byteOrder`（条件必填）。`bytes` 载荷须提供左闭右开的字节范围、数据类型和字节序，按 [TCP 功能参数](#tcp-功能参数)的规则填写。
- `validRange`（`object`，可选）。[数值范围](#数值范围)。

```json
{"topic": "sensor/temperature", "qos": 1, "payloadType": "json", "valuePath": "$.temperature"}
```

### `OPC_UA`

**通信 `config`**

- `endpoint`（非空 `string`，必填）。服务器地址。
- `auth`（`object`，必填性未规定）。按匿名、用户名密码或证书认证方式填写相应凭据。
- `securityMode`、`securityPolicy`（`string`，必填性未规定）。服务器支持的安全模式与策略。
- `certificate`、`key`（条件必填）。签名或加密时提供客户端证书和 RSA 私钥。
- `tls.ca`（可选）。与服务器匹配的证书。
- `timeout`（正数毫秒，必填性未规定）。连接与请求超时。
- `sessionTimeout`（正数毫秒，必填性未规定）。请求的会话超时。

**功能 `config`**

- `nodeId`（非空 `string`，必填）。目标节点。
- `mode`（`string`，必填）。`poll` 为轮询，使用功能通用字段 `samplingInterval`。 `subscribe` 为订阅。
- `publishingInterval`、`samplingInterval`（正数毫秒，必填性未规定）。订阅模式的发布间隔和采样间隔。

### TCP Server

`protocol` 为 `TCP`。

**通信 `config`**

- `deviceIp`（`string`，必填）。网关接受设备连接时看到的来源 IP。
- `devicePort`（`integer`，可选）。设备连接网关时使用的来源端口，范围为 1–65535。同一网关内，同一 IP 可配置多个不同端口，并可有一条省略端口的配置。
- `keepaliveTimeMs`（正数毫秒，可选，默认 10000）。发送 TCP 保活探测前的空闲时长。
- `framing`（`object`，必填）。接收数据的[分帧配置](#tcp-分帧)。

功能 `config` 使用 [TCP 功能参数](#tcp-功能参数)。

### TCP Client

`protocol` 为 `TCP_CLIENT`。

**通信 `config`**

- `host`（非空 `string`，必填）。设备的 IP 地址或主机名。
- `port`（`integer`，必填）。设备监听端口，范围为 1–65535。
- `timeout`（正数毫秒，必填）。分别限制建连和单次请求交换。请求交换从发送请求开始，到读完一帧响应结束。
- `requests`（非空 `object[]`，必填）。共用该设备连接的采集请求。每条请求包含以下字段。
  - `id`（非空 `string`，必填）。请求 ID，在所属通信配置内唯一。
  - `requestHex`（非空 `string`，必填）。发送给设备的固定请求字节，每两个十六进制字符表示一个字节，如 `524541440D0A` 表示 `READ\r\n`。
  - `samplingInterval`（正数 `uint32`，必填）。请求的采样间隔，单位为毫秒。
  - `framing`（`object`，必填）。响应的[分帧配置](#tcp-分帧)。

**功能 `config`**

- `requestId`（非空 `string`，必填）。引用同一通信配置中 `requests` 里的请求 ID。多个功能可引用同一请求，并从同一帧响应取值。

其余字段使用 [TCP 功能参数](#tcp-功能参数)，字节范围以所引用请求的响应帧为准。

### TCP 分帧

- `mode`（`string`，必填）。`fixedLength` 或 `delimiter`。
- `maxFrameLength`（正数 `uint32`，必填）。帧内容的字节数上限，不含结束符。
- `frameLength`（正数 `uint32`，条件必填）。`fixedLength` 模式必填，每帧的固定字节数，须小于或等于 `maxFrameLength`。
- `delimiter`（非空 `string`，条件必填）。`delimiter` 模式必填，按 UTF-8 编码为结束符。帧内容不得包含该字节序列。

```json
{"mode": "fixedLength", "frameLength": 16, "maxFrameLength": 16}
```

```json
{"mode": "delimiter", "delimiter": "\r\n", "maxFrameLength": 1024}
```

### TCP 功能参数

- `byteFrom`、`byteTo`（无符号整数，必填）。完整帧内的左闭右开字节区间，`byteFrom < byteTo`。分隔符模式的偏移从去除结束符后的帧起始处计算。
- `dataType`（`string`，必填）。目标字段类型，`text` 按文本数值处理。
- `byteOrder`（`string`，条件必填）。二进制数值的字节序。
- `encoding`（`string`，必填性未规定）。文本数值的字符编码，当前使用 `utf-8`。

### 数值范围

`validRange` 定义转换后数值的有效范围，包含边界。

- `min`（有限数值，可选）。下限。
- `max`（有限数值，可选）。上限。

同时填写时须满足 `min ≤ max`。

[发布校验](../app.md#配置发布)

## 完整示例

```json
{
  "gatewayId": "gateway_001",
  "name": "一号网关",
  "reportInterval": 1000,
  "devices": [
    {
      "id": "device_001",
      "remark": "一号温度计",
      "communication": [
        {
          "id": "MODBUS_TCP:192.168.1.100:502",
          "protocol": "MODBUS_TCP",
          "config": {
            "host": "192.168.1.100",
            "port": 502,
            "timeout": 2000
          },
          "properties": [
            {
              "id": "property_001",
              "storeHistory": true,
              "transformType": "float32",
              "samplingInterval": 1000,
              "config": {
                "slaveId": 1,
                "functionCode": 3,
                "address": 1,
                "dataType": "float32",
                "byteOrder": "ABCD",
                "validRange": {
                  "min": -40,
                  "max": 125
                }
              },
              "remark": "温度",
              "unit": "°C",
              "displayScale": 1
            }
          ]
        }
      ]
    }
  ]
}
```
