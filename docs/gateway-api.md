# 网关HTTP接口

网关另提供本机 HTTP 状态接口。时间戳使用 Unix 毫秒。

### 响应格式与状态码

响应媒体类型为 `application/json`。成功响应含 `code`（`integer`）和 `data`。

- `200 OK` 请求成功，响应体的 `code` 为 `200`。

### 本机状态

`GET /status`。读取网关当前运行状态。默认监听 `127.0.0.1:9080`，可通过 `GATEWAY_STATUS_ADDR` 设置监听地址。

**请求**。无参数，请求体为空。

**响应 `200 OK`**。`data` 为 camelCase JSON 表示的[网关快照](structure/gateway-snapshot.md)，时间戳和版本均为 JSON 整数。

```json
{
  "code": 200,
  "data": {
    "gatewayId": "gateway_001",
    "timestamp": 1794355200000,
    "version": 4,
    "status": {
      "deviceTotal": 2,
      "connectionTotal": 2,
      "propertyTotal": 2,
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
