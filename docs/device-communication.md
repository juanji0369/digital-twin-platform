# 设备通信库使用指南

修改设备驱动时，按下文所列版本和原生 API 核对调用顺序、类型、时间单位和返回结果。

## Modbus TCP · Goburrow Modbus v0.1.0

1. 用 `modbus.NewTCPClientHandler(address)` 创建处理器，地址格式为 `host:port`。用 `modbus.NewClient(handler)` 创建协议客户端。
2. 在处理器上设置 `SlaveId`（`byte`）、`Timeout` 和 `IdleTimeout`（均为 `time.Duration`）。`Timeout` 默认 10 秒，同一个值分别限制 TCP 建连和一次请求的读写。 `IdleTimeout` 默认 60 秒，非正值禁用空闲关闭。
3. 保持寄存器使用 `ReadHoldingRegisters(address, quantity)`（功能码 03），输入寄存器使用 `ReadInputRegisters(address, quantity)`（功能码 04）。两者都接收零起始地址和连续寄存器数量，类型均为 `uint16`，单次读取 1–125 个寄存器。
4. 先处理返回的错误，再按设备约定的字节序从响应中解码数值。每个寄存器占 2 字节，32 位数值占 2 个连续寄存器，64 位数值占 4 个连续寄存器。协议异常可通过 `*modbus.ModbusError` 读取异常码。

读取时可自动建连，也可先调用处理器的 `Connect()` 验证连接。停用时调用 `Close()`。复用同一处理器且需要切换 `SlaveId` 时，将设置单元标识和执行请求放在同一个串行区间，避免并发请求串用了单元标识。 [Goburrow Modbus API](https://pkg.go.dev/github.com/goburrow/modbus@v0.1.0)

## MQTT · Eclipse Paho MQTT Go v1.5.1

1. 用 `mqtt.NewClientOptions()` 初始化。通过 `AddBroker(uri)` 设置 broker，通过 `SetClientID` 设置客户端标识。账号密码用 `SetUsername`、`SetPassword`，TLS 用 `SetTLSConfig(*tls.Config)`。
2. `SetConnectTimeout(time.Duration)` 限制 TCP/TLS 建连，默认 30 秒。 `SetKeepAlive(time.Duration)` 设置 MQTT 保活，按整秒发送给 broker，默认 30 秒。
3. 用 `mqtt.NewClient(opts)` 创建客户端，调用 `Connect()`。连接和订阅均返回异步 `Token`，用 `mqtt.WaitTokenTimeout(token, timeout)` 等待结果。等待超时只结束本次等待。
4. 通过 `Subscribe(filter, qos, handler)` 或 `SubscribeMultiple(filters, handler)` 注册订阅。等待完成后检查 `*mqtt.SubscribeToken.Result()`，它按过滤器返回 broker 授予的 QoS（0、1、2）或拒绝码（`0x80`）。批量订阅逐项判断。
5. 回调通过 `msg.Topic()` 和 `msg.Payload()` 获取实际主题和完整载荷。默认有序回调应尽快返回，将耗时解码交给回调外处理。

自动重连默认开启，`CleanSession` 默认为 `true`。采用默认会话模式时，在 `SetOnConnectHandler` 注册的回调中恢复订阅，使首次连接和重连走同一流程。需要停止接收时使用 `Unsubscribe`，停用客户端时使用 `Disconnect`。 [Paho MQTT Go API](https://pkg.go.dev/github.com/eclipse/paho.mqtt.golang@v1.5.1)

### JSONPath · OjG v1.26.8

用 `jp.ParseString(path)` 预解析表达式，配置错误在开始采集前即可发现。将收到的 JSON 解析为数据后，调用 `expr.Get(data)` 获取全部匹配项。采集单个数值时检查匹配数量和数值类型。需要区分多项匹配时使用 `Get` 才能检查完整结果。 [OjG JSONPath API](https://pkg.go.dev/github.com/ohler55/ojg/jp)

## OPC UA · gopcua v0.9.1

1. 用 `opcua.GetEndpoints` 发现端点，按服务端公布的安全策略和模式选择端点。用 `SecurityFromEndpoint(endpoint, authType)` 应用端点的安全参数及用户令牌策略，配合 `AuthAnonymous`、`AuthUsername` 或 `AuthCertificate` 设置用户身份。证书身份的 RSA 私钥用 `AuthPrivateKey`，安全通道的应用证书和 RSA 私钥用 `Certificate`、`PrivateKey`。
2. 用 `opcua.NewClient(endpointURL, opts...)` 创建客户端并调用 `Connect(ctx)`。 `DialTimeout` 控制建连，`RequestTimeout` 控制安全通道请求，`SessionTimeout` 设置请求的会话有效期，均接收 `time.Duration`。会话实际超时可通过 `Session.RevisedTimeout()` 获取。
3. 用 `ua.ParseNodeID` 解析节点标识，例如 `ns=2;s=Temperature`。轮询时用 `Client.Read` 读取节点的 `ua.AttributeIDValue`。检查请求错误和每项结果的 `Status` 后再取值。
4. 调用 `Client.Subscribe` 时，将配置的 `publishingInterval` 转为 `time.Duration` 传给 `SubscriptionParameters.Interval`。省略时由库填入默认值（v0.9.1 为 100 毫秒）。调用 `Subscription.Monitor` 创建监控项时，显式将 `RequestedParameters.SamplingInterval` 设为 `-1`，请求以订阅发布间隔作为节点的默认采样间隔。gopcua 监控项构造函数填入的 `0` 表示请求服务端按实际可行的最快速率采样。实际间隔读取服务器返回的 `RevisedPublishingInterval` 和 `RevisedSamplingInterval`。 [gopcua 发布间隔默认值](https://github.com/gopcua/opcua/blob/v0.9.1/subscription.go#L17-L22) · [gopcua 监控项默认值](https://github.com/gopcua/opcua/blob/v0.9.1/subscription.go#L50-L68) · [OPC UA 监控项参数](https://reference.opcfoundation.org/specs/OPC-10000-4/7.21)
5. 处理通知的 `Error`，以及数据变更通知中各监控项的值和状态码。持续消费通知通道。停止订阅时调用 `Subscription.Cancel(ctx)`，停用客户端时调用 `Client.Close(ctx)`。

发布间隔控制订阅通知的节奏，采样间隔控制服务器读取监控项的节奏。 `SubscriptionParameters.MaxKeepAliveCount` 以发布周期计数。 [gopcua API](https://pkg.go.dev/github.com/gopcua/opcua@v0.9.1)

## TCP · Go 标准库

### TCP Server

1. 用 `net.Listen("tcp", address)` 打开网关的共享监听端口。每次 `Accept()` 成功后，从连接的 `RemoteAddr()` 取出 `*net.TCPAddr`，用 `AddrPort()` 获取设备的来源 IP 和端口。
2. 对 `*net.TCPConn` 调用 `SetKeepAliveConfig(net.KeepAliveConfig{...})` 配置 TCP 保活。 `Enable` 启用探测，`Idle` 控制首次探测前的空闲时长，`Interval` 控制探测间隔，`Count` 控制未应答探测次数。读取超时用 `SetReadDeadline` 单独设置。

### TCP Client

1. 用 `net.Dialer.DialContext(ctx, "tcp", address)` 连接设备。可通过 `net.Dialer.Timeout` 设置建连超时。
2. 每次发请求前用 `net.Conn.SetDeadline` 限制本次读写。用 `Write` 写入完整请求，再读取一帧响应。读写失败或超时后关闭连接。

### 读取数据帧

`Read` 返回字节流片段，单次读取可能只得到半帧，也可能得到多帧。固定长度可用 `io.ReadFull` 读满一帧。分隔符模式应跨多次读取匹配完整结束符，并限制累计帧长度。先处理已读到的 `n > 0` 个字节，再处理同次读取返回的错误。 [Go net API](https://pkg.go.dev/net) · [Go io API](https://pkg.go.dev/io#ReadFull)
