<div align="center">

# message

**端到端加密聊天：Go WebSocket 零知识中继，搭配浏览器原生 Web Crypto。**

[English](README.md) · **简体中文**

![Go 1.23](https://img.shields.io/badge/Go-1.23-00ADD8?style=flat-square&logo=go&logoColor=fff)
![React 19](https://img.shields.io/badge/React-19-20232A?style=flat-square&logo=react&logoColor=61DAFB)
![PostgreSQL 16](https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=fff)
![WebSocket](https://img.shields.io/badge/WebSocket-0F172A?style=flat-square)
![Web Crypto](https://img.shields.io/badge/Web_Crypto-API-4338CA?style=flat-square)
![MIT](https://img.shields.io/badge/MIT-0F172A?style=flat-square)

</div>

消息全部在用户浏览器里通过原生 Web Crypto API（`crypto.subtle`）完成加解密。Go 后端只负责认证、验签、WebSocket 转发和存密文，服务端和数据库都看不到聊天明文。

## 加密怎么做的

- **密钥协商与双棘轮**：`frontend/src/crypto/` 实现了类 Signal 的 X3DH 协商和 Double Ratchet 会话，使用 ECDH P-256 协商密钥、ECDSA P-256（SHA-256）做消息与回执签名、AES-256-GCM 加密正文，并在本地计算 60 位安全码用于人工核验。
- **单设备密钥与多设备信任**：每台设备把不可导出的身份密钥和棘轮会话存在本地 IndexedDB（`e2ee-chat-secure-store`），定时轮换签名预密钥（默认 4 小时，最多保留 12 组历史记录以解开在途消息），并维护一次性预密钥池（目标 96 个）。新设备接入需经已有可信设备审批，同时支持历史信封补发与解密重同步恢复。
- **零知识中继**：Go 后端（`backend/internal/server/`）只保存房间关系、公钥包和按设备分发的密文信封（`message_device_envelopes`），不保存私钥，也不参与解密。
- **连接与会话安全**：房间与摘要广播基于 `sync.RWMutex` 保护的 Hub 实现，支持刷新令牌轮换与复用检测，吊销设备、退出或改密会即时踢出对应 WebSocket 会话；限流覆盖登录、建连、发送、编辑和预密钥拉取，并带优雅停机。

## 技术栈

- **后端**：Go 1.23（`net/http`、`gorilla/websocket`、`pgx/v5`、`golang-jwt/jwt/v5`、`golang-migrate/migrate/v4`、`golang.org/x/crypto`、`golang.org/x/time`）+ PostgreSQL 16
- **前端**：React 19、TypeScript、React Router 6、Zustand 5、Vite 5、Vitest、`marked`、`highlight.js`、DOMPurify
- **移动端壳**：仓库内附带 `android-webview/` 和 `ios-webview/`

## 快速开始

### Docker Compose

需要 Docker 和 Docker Compose。

```bash
git clone https://github.com/saudademjj/message.git
cd message
cp .env.example .env
# 编辑 .env，填好 POSTGRES_PASSWORD、JWT_SECRET 和 ADMIN_PASSWORD_HASH
docker compose up -d --build
```

### 本地手动运行

需要 Go 1.23+、Node.js 20+ 和 PostgreSQL 16+。

```bash
# 启动后端
cd backend
go run cmd/server/main.go

# 另开终端启动前端
cd frontend
npm install
npm run dev
```

<details>
<summary>环境变量（<code>.env.example</code>）</summary>

| 变量 | 说明 | 默认值 |
| :--- | :--- | :--- |
| `POSTGRES_DB` | 数据库名 | `chat` |
| `POSTGRES_USER` | 数据库用户 | `chat` |
| `POSTGRES_PASSWORD` | 数据库密码 | 必填 |
| `JWT_SECRET` | JWT 签名密钥 | 必填 |
| `ACCESS_TOKEN_TTL_MINUTES` | 访问令牌有效期（分钟） | `15` |
| `REFRESH_TOKEN_TTL_HOURS` | 刷新令牌有效期（小时） | `336` |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD_HASH` / `ADMIN_ROOM_NAME` | 初始管理员账号与默认房间 | `admin` / bcrypt 哈希 / `admin-secure` |
| `CORS_ORIGIN` | 允许跨域的前端地址 | `http://localhost:8088` |
| `TRUST_PROXY_HEADERS` | 反向代理后是否信任 `X-Forwarded-*` | `false` |
| `LOGIN_RATE_LIMIT_IP_PER_MINUTE` / `WS_RATE_LIMIT_IP_PER_MINUTE` / `CIPHERTEXT_RATE_LIMIT_USER_PER_MINUTE` | 登录、连接与发消息限流（对应还有 `*_BURST`） | `30` / `60` / `120` |
| `GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS` | 停机等待超时（秒） | `20` |
| `VITE_API_BASE` | 前端请求的后端地址 | `http://localhost:8081` |
| `VITE_IDENTITY_ROTATE_MINUTES` / `VITE_IDENTITY_KEY_HISTORY` | 客户端密钥轮换间隔与保留组数 | `240` / `6` |

</details>

<details>
<summary>目录结构与常用命令</summary>

```text
message/
├── backend/
│   ├── cmd/server/           # 服务端入口
│   └── internal/server/      # HTTP 接口、Signal 公钥包、WebSocket Hub、限流、迁移
├── frontend/
│   └── src/
│       ├── crypto/           # Web Crypto X3DH、Double Ratchet、ECDSA 签名、IndexedDB 存储
│       ├── contexts/         # 认证、加密与 WebSocket 状态
│       ├── hooks/            # 消息、在线状态与历史记录 Hooks
│       ├── pages/            # 页面
│       └── stores/           # Zustand 状态
├── android-webview/          # Android WebView 壳
├── ios-webview/              # iOS WebView 壳
└── docker-compose.yml
```

后端检查：

```bash
cd backend
go vet ./...
go test -race -count=1 ./...
```

前端脚本：

```bash
cd frontend
npm run dev
npm run build
npm run typecheck:tests
npm run test
npm run lint
```

</details>

## 许可证

[MIT](LICENSE)
