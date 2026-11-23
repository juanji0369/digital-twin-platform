# 工业设备监控大屏设计

网关采集设备数据并保存本地历史，通过 gRPC 向中心平台上报读数和状态。中心平台发布采集配置，通过 HTTP 和 WebSocket 向前端提供配置、实时状态和历史查询。前端提供监控大屏和网关管理。

| 端 | 设计 | 存储 | 接口 |
| --- | --- | --- | --- |
| 网关（Gateway） | [采集与运行](gateway.md)、[设备通信库使用指南](device-communication.md) | [生效配置与本地历史](gateway-database.md) | [网关 gRPC](gRPC.md)、[本机状态接口](gateway-api.md) |
| 中心平台（App） | [配置发布与运行监控](app.md) | [配置与事件](app-database.md) | [浏览器 HTTP 与 WebSocket](api.md)、[网关 gRPC](gRPC.md) |
| 前端（Frontend） | [大屏、网关管理与历史查询](frontend.md) | [浏览器本地存储](frontend.md#浏览器本地存储) | [平台接口](api.md) |

[网关配置结构](structure/gateway-configuration.md)展示网关、设备、通信配置与功能的完整层级。

[网关快照结构](structure/gateway-snapshot.md)定义状态上报、运行状态查询和状态变动历史共用的字段。

[网关采集数据](structure/gateway-sample.md)定义实时采集批次和历史样本。[App 事件](structure/app-event.md)定义业务事件记录。

[DuckDB 归档与清理](DuckDB.md)说明网关业务库与中心平台事件库共用的归档、保留与清理规则。
