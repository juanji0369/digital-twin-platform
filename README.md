# 工业设备监控平台

App 管理网关、配置发布和审计。Gateway 独立运行，通过 TCP、Modbus TCP、MQTT 和 OPC UA 采集数据并在本地保存历史。Gateway 通过 TLS 连接 App，在同一个 gRPC channel 上发起 unary 调用并建立各功能所需的流。Frontend 提供独立的监控大屏和管理端。

## 环境

| 项目 | 开发环境 |
| --- | --- |
| App | Go 1.27.3，启用 CGO，C 编译器，读写数据目录的权限，TLS 证书和私钥 |
| Gateway | Go 1.27.3，启用 CGO，C 编译器，读写数据目录的权限，可访问 App gRPC 及设备网络 |
| Frontend | Bun 1.3.14 |

macOS 可用 Xcode Command Line Tools 提供编译器。以下命令从仓库根目录运行，示例使用 `127.0.0.1`。

## 准备 TLS 证书

App 的 HTTPS 和 gRPC 使用同一套服务端证书。证书的 SAN 需包含浏览器和 Gateway 实际连接的域名或 IP。

### 本机或独立内网

使用 OpenSSL 3 或更新版本创建私有 CA 并签发 App 证书。

```sh
mkdir -p data/tls
./scripts/generate-tls.sh init-ca data/tls/ca
./scripts/generate-tls.sh issue data/tls/ca data/tls/app IP:127.0.0.1 DNS:localhost
```

App 使用 `data/tls/app/app.pem` 和 `data/tls/app/app.key`。将 `data/tls/ca/ca.pem` 导入浏览器的信任库，并交给 Gateway 作为 `APP_CA_CERT`。在 macOS 可用「钥匙串访问」导入并信任这张根 CA。CA 私钥 `ca.key` 留在签发端，App 和 Gateway 都只需要各自的证书材料。

服务器域名或 IP 变化时，用同一个 CA 为新 SAN 签发证书。脚本要求新的输出目录，便于验证新证书后切换 App 的证书路径。私有 CA 有效期为十年，脚本签发的服务端证书有效期为一年。

### 企业 CA 或公共 CA

- **企业 CA**：运行 `./scripts/generate-tls.sh csr data/tls/request DNS:monitor.example.com`。将生成的 `app.csr` 提交给企业 PKI，索取服务器证书、所需中间证书及可信根证书。App 使用服务器证书在前、中间证书在后的 PEM 链，以及生成的 `app.key`。通过企业信任库部署可信根，或把根证书 PEM 提供给 Gateway 的 `APP_CA_CERT`。
- **公共 CA**：使用具备域名控制权的证书服务，例如用 Certbot 通过 ACME 申请 Let's Encrypt 证书。App 使用签发结果的完整证书链和对应私钥。Gateway 和浏览器信任该 CA 的证书链时使用系统信任库即可。 [Let's Encrypt 申请指南](https://letsencrypt.org/getting-started/)

## 1. 构建 Frontend

```sh
(cd frontend && bun install --frozen-lockfile && bun run build)
```

构建输出位于 `frontend/dist`。App 通过 HTTPS 提供页面与 API。前端开发服务、代理与类型检查见 [Frontend 启动说明](frontend/README.md)。

## 2. 启动 App

启动前在部署配置中提供固定管理员的账号、密码哈希和 JWT 签名密钥。登录成功后，App 将 JWT 写入 `HttpOnly` Cookie。 [管理端认证设计](docs/app.md#管理端认证)

首次部署时，可在启动 App 的同一个终端运行以下命令。

```sh
export APP_ADMIN_USERNAME=admin
export APP_ADMIN_PASSWORD_HASH="$(htpasswd -nBC 12 "$APP_ADMIN_USERNAME" | cut -d: -f2-)"
export APP_JWT_SECRET="$(openssl rand -hex 32)"
```

`htpasswd` 会提示输入两次密码。登录时使用配置的用户名和输入的原始密码。`openssl rand -hex 32` 生成 64 个十六进制字符，可直接用作签名密钥。

将生成的哈希和密钥保存到部署配置，重启时复用。更换签名密钥会使已有登录失效。若将 bcrypt 哈希直接写入 Shell 脚本，用单引号包住完整哈希，避免其中的 `$` 被展开。

完成配置后启动 App。

```sh
CGO_ENABLED=1 APP_TLS_CERT="$PWD/data/tls/app/app.pem" APP_TLS_KEY="$PWD/data/tls/app/app.key" \
  go run ./app/cmd/app
```

| 环境变量 | 默认值 |
| --- | --- |
| `APP_TLS_CERT`、`APP_TLS_KEY` | 必填，PEM 证书链与私钥 |
| `APP_ADMIN_USERNAME` | 必填，管理员账号 |
| `APP_ADMIN_PASSWORD_HASH` | 必填，bcrypt 密码哈希 |
| `APP_JWT_SECRET` | 必填，至少 32 字节的签名密钥 |
| `APP_DATA_PATH` | `./data/app` |
| `APP_WEB_PATH` | `./frontend/dist` |
| `APP_HTTP_ADDR` | `127.0.0.1:8443` |
| `APP_GRPC_ADDR` | `127.0.0.1:9443` |

打开 <https://127.0.0.1:8443/management/gateways>，使用部署时配置的管理员账号登录并创建网关。保存界面显示的接入凭据。

## 3. 启动 Gateway

使用管理端创建的 ID 和 Token。将 `APP_CA_CERT` 指向 App 证书的可信根 CA。如果证书链由系统信任的 CA 签发，可以省略该变量。

```sh
export GATEWAY_ID=gateway_001
read -r -s GATEWAY_TOKEN
export GATEWAY_TOKEN
CGO_ENABLED=1 APP_GRPC_ADDR=127.0.0.1:9443 APP_CA_CERT="$PWD/data/tls/ca/ca.pem" \
  go run ./gateway/cmd/gateway
```

`read` 等待输入网关 Token，输入后按回车。多个 Gateway 实例需要使用独立的本地数据目录、本机状态端口和 TCP 设备监听端口。

在管理端删除网关会清除该网关在 App 中的配置和接入凭据。重新登记相同 ID 后，使用新 Token 和空的 `GATEWAY_CONFIG_DIR` 启动 Gateway，使其从版本 0 拉取配置。 [网关本地存储](docs/gateway-database.md#配置文件)

| 环境变量 | 默认值 |
| --- | --- |
| `GATEWAY_ID`、`GATEWAY_TOKEN`、`APP_GRPC_ADDR` | 必填 |
| `APP_CA_CERT` | 系统信任根 |
| `GATEWAY_CONFIG_DIR` | `./data/gateway/config` |
| `BUSINESS_DATA_PATH` | `./data/gateway/business` |
| `GATEWAY_STATUS_ADDR` | `127.0.0.1:9080` |
| `GATEWAY_TCP_ADDR`（设备接入地址） | `:9101` |

在管理端配置设备、通信参数和采集项，保存并发布。Gateway 连接后获取配置并采集。访问 <https://127.0.0.1:8443/dashboard> 查看网关状态和汇总。在「配置曲线」中选择要订阅的功能，保存后查看实时读数曲线。

## 开发检查与协议生成

```sh
go test ./api/... ./app/... ./gateway/... ./internal/...
(cd frontend && bun run lint && bun run typecheck && bun run build)
```

[设计文档](docs/README.md)包含 API、配置与存储规则。仓库的 RPC 定义见 [gateway.proto](api/gatewayrpc/gateway.proto)。生成工具需要 protoc 32.1、protoc-gen-go 1.36.9 和 protoc-gen-go-grpc 1.5.1。

```sh
./scripts/generate-proto.sh
./scripts/generate-proto.sh --check
```
