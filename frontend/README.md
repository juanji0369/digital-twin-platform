# Frontend

使用 Bun 1.3.14 安装依赖并运行前端工具。从 `frontend/` 目录执行以下命令。构建输出位于 `dist/`，由 App 通过 HTTPS 提供。

```sh
bun install --frozen-lockfile
bun run build
```

## 本地开发

按[项目说明](../README.md)启动 App。为 Vite 提供用于 `127.0.0.1` 的 HTTPS 证书和私钥，并让 Vite 信任 App 的签发 CA。Vite 将 `/api` 和同源 WebSocket 转发至 App。App 证书由系统信任的 CA 签发时可省略 `APP_CA_CERT`。

```sh
APP_TLS_CERT=/absolute/path/app.pem APP_TLS_KEY=/absolute/path/app.key \
APP_CA_CERT=/absolute/path/ca.pem VITE_APP_ORIGIN=https://127.0.0.1:8443 \
  bun run dev
```

在浏览器信任签发 CA 后，打开 <https://127.0.0.1:3000>。`VITE_APP_ORIGIN` 默认指向 `https://127.0.0.1:8443`。

文件路由在 `src/routes/`。Vite 启动和构建时由 TanStack Router 插件生成路由树。离线修改路由后可显式生成，再执行静态检查。

```sh
bun run generate-routes
bun run typecheck
bun run lint
```

页面和实时数据约定见[前端设计](../docs/frontend.md)。
