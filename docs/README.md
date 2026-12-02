# 工业设备监控大屏设计

网关按中心平台下发的配置采集数据，通过 gRPC 上报读数、状态快照和诊断日志。普通采集批次和状态快照遇到 gRPC 连接错误时进入网关补传缓存。中心平台统一使用 PostgreSQL + TimescaleDB，配置使用普通表，平台事件、采集历史和状态快照历史使用超表。中心平台通过 HTTP 和 WebSocket 向前端提供配置、实时状态和历史查询。前端提供监控大屏和网关管理。

| 端 | 设计 | 存储 | 接口 |
| --- | --- | --- | --- |
| 网关（Gateway） | [采集与运行](gateway.md)、[设备通信库使用指南](device-communication.md) | [补传缓存与日志](gateway-database.md) | [网关 gRPC](gRPC.md)、[本机状态接口](gateway-api.md) |
| 中心平台（App） | [配置发布与运行监控](app.md) | [配置、历史与事件](app-database.md) | [浏览器 HTTP 与 WebSocket](api.md)、[网关 gRPC](gRPC.md) |
| 前端（Frontend） | [大屏、网关管理与历史查询](frontend.md) | [浏览器本地存储](frontend.md#浏览器本地存储) | [平台接口](api.md) |

[网关配置结构](structure/gateway-configuration.md)展示网关、设备、通信配置与功能的完整层级。

[网关快照结构](structure/gateway-snapshot.md)定义状态上报、运行状态查询和状态变动历史共用的字段。

[网关采集数据](structure/gateway-sample.md)定义采集批次和历史查询样本。[App 事件](structure/app-event.md)定义业务事件记录。
