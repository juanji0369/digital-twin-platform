# 网关采集数据

时间戳使用 Unix 毫秒。

## 采集数据结构

- `deviceId`（非空 `string`）。采集时的设备 ID。
- `propertyId`（非空 `string`）。采集时的功能 ID。
- `timestamp`（`integer`）。采集结果到达网关的时间。
- `value`（`number`，条件必填）。采集正常时提供有限数值，零值有效。
- `code`（非空 `string`，条件必填）。采集异常时提供 [错误码](#质量)。
- `transformType`（`string`，条件必填）。`float64` 数值须显式提供，默认的 `float32` 可省略。

浏览器 JSON 的 `value` 和 `code` 二选一。gRPC 对应的字段为 `value`（float32）、`value_float64`（float64）和 `code`，三选一。

```json
{
  "deviceId": "device_001",
  "propertyId": "property_001",
  "timestamp": 1794355200000,
  "value": 23.5
}
```

## 采集数据上报结构

普通上报、重点上报与历史补传均使用 `CollectionReportReq` 按设备分组传递同一配置版本的采集结果。同一设备组可以包含不同采集时刻的结果。

- `timestamp`（`integer`）。网关生成上报批次的时间。
- `version`（`uint64`）。批次中样本使用的网关生效配置版本。
- `devices`（非空数组）。每个设备最多一组。
  - `deviceId`（非空 `string`）。设备 ID。
  - `samples`（非空数组）。该设备在本批次中的功能样本。同一功能可以携带多个不同时间戳的样点，同一功能和时间戳只保留最后收到的一条。
    - `propertyId`（非空 `string`）。功能 ID。
    - `timestamp`（`integer`，可选）。该条采集结果到达网关的时间。省略时使用顶层 `timestamp`。App 优先使用样点时间，缺省时取批次顶层时间。
    - `value`（`number`，条件必填）。采集正常时的有限数值。
    - `code`（非空 `string`，条件必填）。采集异常时的错误码。
    - `transformType`（`string`，条件必填）。`float64` 数值须显式提供，默认的 `float32` 可省略。

结果字段沿用 `Sample` 的 JSON 和 gRPC 编码规则。

```json
{
  "timestamp": 1794355200100,
  "version": 4,
  "devices": [
    {
      "deviceId": "device_001",
      "samples": [
        {
          "propertyId": "property_001",
          "timestamp": 1794355200010,
          "value": 23.5
        },
        {
          "propertyId": "property_001",
          "timestamp": 1794355200030,
          "value": 23.7
        },
        {
          "propertyId": "property_002",
          "code": "OUT_OF_RANGE"
        }
      ]
    }
  ]
}
```

## 质量

驱动按协议配置解码原始数据，再按 `transformType` 转换输出精度。布尔、字符串输入必须有明确转换规则。转换溢出按 `CONVERSION_ERROR` 处理。
转换后的数值超出[有效范围](gateway-configuration.md#数值范围)时输出 `OUT_OF_RANGE`。

| code | 错误原因 |
| --- | --- |
| CONNECTION_ERROR | 连接失败或中断 |
| TIMEOUT | 连接或响应超时 |
| PROTOCOL_ERROR | 协议错误响应、长度不符或响应不匹配 |
| DECODE_ERROR | 按类型或字节序解码失败 |
| CONVERSION_ERROR | 转换失败，或结果为 NaN、Infinity 等非有限数 |
| OUT_OF_RANGE | 有限数值超出有效范围 |
| PROTOCOL_QUALITY_BAD | 协议质量无效或不确定 |

检查通过时携带有限数值及必要的精度标记。检查失败时只携带 `code`。协议原生质量为 bad 或 uncertain 时映射为 `PROTOCOL_QUALITY_BAD`，可明确识别为连接、超时或解码错误时使用相应错误码。原始质量码和具体错误原因用于运行诊断。已记录的错误码随采集结果保留。
