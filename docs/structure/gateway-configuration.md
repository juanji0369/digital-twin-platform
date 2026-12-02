# 网关配置结构

字段标注适用于完整配置。保存草稿时可暂缺部分参数，已有设备、通信配置、采集请求和功能须携带原 ID。「必填性未规定」表示现有协议文档未定义该字段能否省略。

## 网关

- `gatewayId`（`string`，必填）。网关 ID。
- `name`（`string`，必填）。网关名称，去除首尾空白后为 1–100 字符。
- `reportInterval`（`integer`，可选）。普通采集上报间隔，单位为毫秒，默认 1000。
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
- `config`（`object`，必填）。连接和会话参数，字段由 `protocol` 决定。
- `requests`（非空 `object[]`）。轮询请求列表。Modbus TCP 和 TCP Client 必填，OPC UA 有轮询功能时必填。
- `subscriptions`（非空 `object[]`）。数据到达时触发的采集功能，包括 MQTT 主题消息、OPC UA 节点通知和 TCP Server 收到的设备数据帧。MQTT 和 TCP Server 必填，OPC UA 有订阅功能时必填。每项配置一个[功能](#功能)。

## 采集请求

- `id`（非空 `string`，必填）。请求 ID，在所属通信配置内唯一。
- `samplingInterval`（正数 `uint32`，必填）。轮询间隔，单位为毫秒。
- `properties`（非空 `object[]`，必填）。从同一次请求的响应取值的功能。

协议专用参数与请求通用字段同级，见[协议参数](#协议参数)。

## 功能

- `id`（`string`，必填）。非空功能 ID，在所属设备内唯一。前端随机生成新 ID，在同一设备内变更请求或通信归属时沿用原 ID。
- `remark`（`string`，可选）。展示备注。
- `unit`（`string`，可选）。展示单位。
- `displayScale`（`float64`，可选，默认 `1`）。展示乘数，使用有限非负的 JSON 数字。App 仅在通过 WebSocket 推送 `samplesReported` 时，将网关提供的 `value` 乘以此值。[展示值处理](../app.md#展示值处理)
- `transformType`（`string`，可选）。`float32` 或 `float64`，默认 `float32`。
- `storeHistory`（`boolean`，可选）。App 是否按当前发布配置保存收到的样点，默认 `true`。
- `reportAllSamples`（`boolean`，可选）。网关是否上报每轮累积的各个时间戳的样点。默认 `false`，即每个功能每轮只保留最新样点。
- `priorityReport`（`boolean`，可选）。是否经重点采集流上报，默认 `false`。
- `config`（`object`，必填）。字段由所属通信配置的协议决定。

## 协议参数

### `MODBUS_TCP`

**通信 `config`**

- `host`（`string`，必填）。设备地址。
- `port`（`integer`，必填）。设备端口。
- `timeout`（正数毫秒，必填）。连接与响应分别计时。
- `idleTimeout`（正数毫秒，可选，默认 30000）。达到该空闲时长后关闭连接。

**轮询请求**

- `slaveId`（`integer`，必填）。目标从站，范围为 0–247。
- `functionCode`（`integer`，必填）。`1` 读线圈，`2` 读离散输入，`3` 读保持寄存器，`4` 读输入寄存器。
- `startAddress`（`integer`，必填）。从零开始的地址，范围为 0–65535。
- `quantity`（`integer`，必填）。从起始地址连续读取的地址数。功能码 `1` 和 `2` 允许 1–2000，`3` 和 `4` 允许 1–125。最后一个地址须在 0–65535 内。[Modbus 协议规范 §6.1–6.4](https://www.modbus.org/file/secure/modbusprotocolspecification.pdf#page=11)

**功能 `config`**

- `offset`（非负 `integer`，必填）。相对请求起始地址的偏移，从 0 开始。功能码 `1` 和 `2` 按位计，`3` 和 `4` 按寄存器计。
- `dataType`（`string`，必填）。功能码 `1` 和 `2` 使用 `bool`，占一个地址。功能码 `3` 和 `4` 按类型占用连续寄存器。`int16`、`uint16` 占 1 个，`int32`、`uint32`、`float32` 占 2 个，`int64`、`uint64`、`float64` 占 4 个。
- `byteOrder`（`string`，寄存器读取时必填）。按设备定义填写，字母依次表示响应中各字节在数值中的位置，`A` 为最高位字节。16 位取 `AB` 或 `BA`。32 位取 `ABCD`、`BADC`、`CDAB` 或 `DCBA`。64 位取 `ABCDEFGH`、`BADCFEHG`、`GHEFCDAB` 或 `HGFEDCBA`。
- `validRange`（`object`，可选）。[数值范围](#数值范围)。

发布时校验请求参数和功能取值范围。`offset` 与功能占用地址数之和不得超过 `quantity`。例如，从地址 10 读取 7 个寄存器时，偏移 0 的 `uint16` 取地址 10，偏移 1 的 `float32` 取地址 11–12，偏移 3 的 `float64` 取地址 13–16。只读一个地址时，`quantity` 填 `1`。

需要保留 `float64` 解码值的双精度时，在功能上设置 `transformType: "float64"`。`int64` 和 `uint64` 按浮点数上报，即使使用 `float64`，绝对值超过 `2^53 - 1` 的整数也可能丢失精度。

### `MQTT`

**通信 `config`**

- `broker`（非空 `string`，必填）。包含协议、主机及 1–65535 的端口。同一网关内的 broker 端点须唯一。
- `clientId`（非空 `string`，必填）。同一 broker 上使用独立的客户端标识。
- `username`、`password`（`string`，可选）。按 broker 的认证要求填写。
- `timeout`（正数 `uint32`，必填）。连接等待超时，单位为毫秒。
- `keepaliveTimeMs`（正数毫秒，可选，默认 10000）。保活间隔，须为整秒。
- `tls`（`object`，可选）。CA、客户端证书及私钥配置。

**订阅功能 `config`**

- `topic`（非空 `string`，必填）。订阅主题过滤器。同一主题可配置多个订阅功能，各功能按自己的规则从消息中取值。
- `qos`（`integer`，可选，默认 0）。取 0、1 或 2。
- `payloadType`（`string`，必填）。`json` 或 `bytes`。
- `valuePath`（`string`，条件必填）。`json` 载荷须填写指向单个数值的 JSONPath。
- `byteFrom`、`byteTo`、`dataType`、`byteOrder`（条件必填）。`bytes` 载荷须提供左闭右开的字节范围、数据类型和字节序，按 [TCP 功能参数](#tcp-property-fields)的规则填写。
- `validRange`（`object`，可选）。[数值范围](#数值范围)。

```json
{
  "id": "MQTT:tcp://192.168.1.103:1883:gateway_001",
  "protocol": "MQTT",
  "config": { "broker": "tcp://192.168.1.103:1883", "clientId": "gateway_001", "timeout": 2000 },
  "subscriptions": [
    {
      "id": "mqtt-temperature",
      "config": { "topic": "sensor/environment", "qos": 1, "payloadType": "json", "valuePath": "$.temperature" }
    },
    {
      "id": "mqtt-humidity",
      "config": { "topic": "sensor/environment", "qos": 1, "payloadType": "json", "valuePath": "$.humidity" }
    }
  ]
}
```

### `OPC_UA`

**通信 `config`**

- `endpoint`（非空 `string`，必填）。服务器地址。
- `auth`（`object`，必填性未规定）。按匿名、用户名密码或证书认证方式填写相应凭据。
- `securityMode`、`securityPolicy`（`string`，必填性未规定）。服务器支持的安全模式与策略。
- `certificate`、`key`（条件必填）。签名或加密时提供客户端证书和 RSA 私钥。
- `tls.ca`（可选）。与服务器匹配的证书。
- `timeout`（正数 `uint32`，必填）。连接与请求超时，单位为毫秒。
- `sessionTimeout`（正数 `uint32`，必填）。向服务端请求的会话超时，单位为毫秒。

**轮询请求**

每次轮询在同一个 `Read` 请求中读取该请求下各功能对应的节点。

**功能 `config`**

- `nodeId`（非空 `string`，必填）。目标节点。
- `publishingInterval`（正数 `uint32`，订阅功能可选）。向服务器请求的发布间隔，单位为毫秒。省略时，网关使用 gopcua 的默认发布间隔，当前为 100 毫秒。

同一通信配置可同时包含轮询和订阅。网关轮询 `requests[].properties[]` 中的节点，并在同一会话上为 `subscriptions[]` 中的节点按功能创建订阅。实际发布间隔由服务端确定。[订阅参数的驱动用法](../device-communication.md#opc-ua--gopcua-v091)

以下通信配置同时包含一组轮询节点和一个订阅节点。

```json
{
  "id": "OPC_UA:opc.tcp://192.168.1.101:4840",
  "protocol": "OPC_UA",
  "config": { "endpoint": "opc.tcp://192.168.1.101:4840", "timeout": 2000, "sessionTimeout": 30000 },
  "requests": [
    {
      "id": "read-motor",
      "samplingInterval": 1000,
      "properties": [
        { "id": "motor-speed", "config": { "nodeId": "ns=2;s=Motor.Speed" } },
        { "id": "motor-current", "config": { "nodeId": "ns=2;s=Motor.Current" } }
      ]
    }
  ],
  "subscriptions": [
    { "id": "motor-alarm", "config": { "nodeId": "ns=2;s=Motor.Alarm" } }
  ]
}
```

### TCP Server

`protocol` 为 `TCP`。

**通信 `config`**

- `deviceIp`（`string`，必填）。网关接受设备连接时看到的来源 IP。
- `devicePort`（`integer`，可选）。设备连接网关时使用的来源端口，范围为 1–65535。同一网关内，同一 IP 可配置多个不同端口，并可有一条省略端口的配置。
- `keepaliveTimeMs`（正数毫秒，可选，默认 10000）。发送 TCP 保活探测前的空闲时长。
- `framing`（`object`，必填）。接收数据的[分帧配置](#tcp-framing)。

**订阅功能 `config`**

设备主动连接网关并发送数据。完整帧到达时，网关按 `subscriptions[]` 中各功能的字节范围和解码规则从同一帧取值。功能 `config` 使用 [TCP 功能参数](#tcp-property-fields)。

```json
{
  "id": "TCP:192.168.1.104",
  "protocol": "TCP",
  "config": {
    "deviceIp": "192.168.1.104",
    "framing": { "mode": "fixedLength", "frameLength": 4, "maxFrameLength": 4 }
  },
  "subscriptions": [
    {
      "id": "tcp-server-temperature",
      "config": { "byteFrom": 0, "byteTo": 2, "dataType": "uint16", "byteOrder": "AB" }
    },
    {
      "id": "tcp-server-humidity",
      "config": { "byteFrom": 2, "byteTo": 4, "dataType": "uint16", "byteOrder": "AB" }
    }
  ]
}
```

### TCP Client

`protocol` 为 `TCP_CLIENT`。

**通信 `config`**

- `host`（非空 `string`，必填）。设备的 IP 地址或主机名。
- `port`（`integer`，必填）。设备监听端口，范围为 1–65535。
- `timeout`（正数毫秒，必填）。分别限制建连和单次请求交换。请求交换从发送请求开始，到读完一帧响应结束。

**轮询请求**

- `requestHex`（非空 `string`，必填）。发送给设备的固定请求字节，每两个十六进制字符表示一个字节，如 `524541440D0A` 表示 `READ\r\n`。
- `framing`（`object`，必填）。响应的[分帧配置](#tcp-framing)。

**功能 `config`**

同一请求下的功能从同一响应帧取值。各功能使用 [TCP 功能参数](#tcp-property-fields)指定自己在帧内的字节范围和解码方式。

以下请求每 1000 毫秒发送一次 `READ\r\n`，读取一帧 4 字节的响应。响应为 `00 17 00 65` 时，温度从 `[0, 2)` 取值为 23，压力从 `[2, 4)` 取值为 101。两个功能结果共享本次采样时间。

```json
{
  "id": "TCP_CLIENT:192.168.1.102:9000",
  "protocol": "TCP_CLIENT",
  "config": {
    "host": "192.168.1.102",
    "port": 9000,
    "timeout": 2000
  },
  "requests": [
    {
      "id": "read-environment",
      "requestHex": "524541440D0A",
      "samplingInterval": 1000,
      "framing": {
        "mode": "fixedLength",
        "frameLength": 4,
        "maxFrameLength": 4
      },
      "properties": [
        {
          "id": "temperature",
          "remark": "温度",
          "unit": "°C",
          "config": { "byteFrom": 0, "byteTo": 2, "dataType": "uint16", "byteOrder": "AB" }
        },
        {
          "id": "pressure",
          "remark": "压力",
          "unit": "kPa",
          "config": { "byteFrom": 2, "byteTo": 4, "dataType": "uint16", "byteOrder": "AB" }
        }
      ]
    }
  ]
}
```

<a name="tcp-framing"></a>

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

<a name="tcp-property-fields"></a>

### TCP 功能参数

- `byteFrom`、`byteTo`（无符号整数，必填）。完整帧内的左闭右开字节区间，`byteFrom < byteTo`。分隔符模式的偏移从去除结束符后的帧起始处计算。
- `dataType`（`string`，必填）。目标字段类型，`text` 按文本数值处理。
- `byteOrder`（`string`，条件必填）。二进制数值的字节序。
- `encoding`（`string`，必填性未规定）。文本数值的字符编码，当前使用 `utf-8`。

发布 TCP 配置时，按功能所属的分帧配置校验字节范围。固定长度模式要求 `byteTo ≤ frameLength`。分隔符模式要求 `byteTo ≤ maxFrameLength`，实际帧内容短于某个功能的 `byteTo` 时，只为该功能返回错误。二进制字段的字节数须与 `dataType` 的宽度一致。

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
      "remark": "一号环境监测设备",
      "communication": [
        {
          "id": "MODBUS_TCP:192.168.1.100:502",
          "protocol": "MODBUS_TCP",
          "config": {
            "host": "192.168.1.100",
            "port": 502,
            "timeout": 2000
          },
          "requests": [
            {
              "id": "read-status",
              "slaveId": 1,
              "functionCode": 3,
              "startAddress": 1,
              "quantity": 1,
              "samplingInterval": 1000,
              "properties": [
                {
                  "id": "property_003",
                  "remark": "设备状态",
                  "config": {
                    "offset": 0,
                    "dataType": "uint16",
                    "byteOrder": "AB"
                  }
                }
              ]
            },
            {
              "id": "read-environment",
              "slaveId": 1,
              "functionCode": 3,
              "startAddress": 10,
              "quantity": 3,
              "samplingInterval": 1000,
              "properties": [
                {
                  "id": "property_001",
                  "storeHistory": true,
                  "reportAllSamples": true,
                  "priorityReport": true,
                  "transformType": "float32",
                  "config": {
                    "offset": 1,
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
                },
                {
                  "id": "property_002",
                  "remark": "湿度",
                  "unit": "%",
                  "config": {
                    "offset": 0,
                    "dataType": "uint16",
                    "byteOrder": "AB"
                  }
                }
              ]
            }
          ]
        }
      ]
    }
  ]
}
```
