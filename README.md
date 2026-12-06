<div align="center">

# message

**End-to-end encrypted chat with a zero-knowledge Go WebSocket relay and browser-side Web Crypto.**

**English** · [简体中文](README.zh-CN.md)

![Go 1.23](https://img.shields.io/badge/Go-1.23-00ADD8?style=flat-square&logo=go&logoColor=fff)
![React 19](https://img.shields.io/badge/React-19-20232A?style=flat-square&logo=react&logoColor=61DAFB)
![PostgreSQL 16](https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=fff)
![WebSocket](https://img.shields.io/badge/WebSocket-0F172A?style=flat-square)
![Web Crypto](https://img.shields.io/badge/Web_Crypto-API-4338CA?style=flat-square)
![MIT](https://img.shields.io/badge/MIT-0F172A?style=flat-square)

</div>

Messages are encrypted and decrypted on the client with the browser's built-in Web Crypto API (`crypto.subtle`). The Go backend authenticates sessions, verifies signatures, routes WebSocket frames, and stores ciphertext in PostgreSQL without ever seeing plaintext.

## How encryption works

- **Key agreement and ratchet**: Implements Signal-style X3DH and Double Ratchet in `frontend/src/crypto/` using ECDH P-256 for key agreement, ECDSA P-256 (SHA-256) for payload and acknowledgment signatures, AES-256-GCM for per-message content encryption, and 60-digit safety numbers for out-of-band verification.
- **Per-device identity and multi-device trust**: Each device keeps its non-extractable identity keys and ratchet sessions in IndexedDB (`e2ee-chat-secure-store`), publishes signed prekeys (rotated every 4 hours by default, keeping up to 12 historical entries for in-flight messages) and a pool of one-time prekeys (target 96). New devices require approval from an existing trusted device, and missing envelopes can be recovered via envelope refill and resync.
- **Zero-knowledge relay**: The Go server (`backend/internal/server/`) stores rooms, memberships, public key bundles, and per-device ciphertext envelopes (`message_device_envelopes`). It never holds private keys or decrypts message bodies.
- **WebSocket hub and protections**: Room and summary fan-out use a `sync.RWMutex`-guarded hub with JWT access tokens, rotating refresh tokens with reuse detection, immediate WebSocket eviction on device revocation/logout/password change, rate limits across login, WebSocket, sends, edits, and prekey fetches, and graceful shutdown.

## Stack

- **Backend**: Go 1.23 (`net/http`, `gorilla/websocket`, `pgx/v5`, `golang-jwt/jwt/v5`, `golang-migrate/migrate/v4`, `golang.org/x/crypto`, `golang.org/x/time`) and PostgreSQL 16
- **Frontend**: React 19, TypeScript, React Router 6, Zustand 5, Vite 5, Vitest, `marked`, `highlight.js`, DOMPurify
- **Mobile wrappers**: `android-webview/` and `ios-webview/`

## Quick start

### Docker Compose

Needs Docker with Compose support.

```bash
git clone https://github.com/saudademjj/message.git
cd message
cp .env.example .env
# Edit .env and set POSTGRES_PASSWORD, JWT_SECRET, and ADMIN_PASSWORD_HASH
docker compose up -d --build
```

### Run locally without Docker

Needs Go 1.23+, Node.js 20+, and PostgreSQL 16+.

```bash
# Backend
cd backend
go run cmd/server/main.go

# Frontend (in another terminal)
cd frontend
npm install
npm run dev
```

<details>
<summary>Environment variables (<code>.env.example</code>)</summary>

| Variable | Description | Default |
| :--- | :--- | :--- |
| `POSTGRES_DB` | Database name | `chat` |
| `POSTGRES_USER` | Database user | `chat` |
| `POSTGRES_PASSWORD` | Database password | required |
| `JWT_SECRET` | Signing secret for JWTs | required |
| `ACCESS_TOKEN_TTL_MINUTES` | Access token lifetime (minutes) | `15` |
| `REFRESH_TOKEN_TTL_HOURS` | Refresh token lifetime (hours) | `336` |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD_HASH` / `ADMIN_ROOM_NAME` | Bootstrap admin credentials and default room | `admin` / bcrypt hash / `admin-secure` |
| `CORS_ORIGIN` | Allowed frontend origin | `http://localhost:8088` |
| `TRUST_PROXY_HEADERS` | Trust `X-Forwarded-*` headers behind a reverse proxy | `false` |
| `LOGIN_RATE_LIMIT_IP_PER_MINUTE` / `WS_RATE_LIMIT_IP_PER_MINUTE` / `CIPHERTEXT_RATE_LIMIT_USER_PER_MINUTE` | Rate limits (plus `*_BURST` overrides) | `30` / `60` / `120` |
| `GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS` | Shutdown timeout (seconds) | `20` |
| `VITE_API_BASE` | Backend URL used by the frontend | `http://localhost:8081` |
| `VITE_IDENTITY_ROTATE_MINUTES` / `VITE_IDENTITY_KEY_HISTORY` | Client key rotation interval and retained history | `240` / `6` |

</details>

<details>
<summary>Project layout & scripts</summary>

```text
message/
├── backend/
│   ├── cmd/server/           # Server entrypoint
│   └── internal/server/      # HTTP handlers, Signal bundles, WebSocket hub, rate limits, migrations
├── frontend/
│   └── src/
│       ├── crypto/           # Web Crypto X3DH, Double Ratchet, ECDSA signatures, IndexedDB store
│       ├── contexts/         # Auth, Crypto, and WebSocket providers
│       ├── hooks/            # Messaging, presence, and history hooks
│       ├── pages/            # Views
│       └── stores/           # Zustand state
├── android-webview/          # Android WebView wrapper
├── ios-webview/              # iOS WebView wrapper
└── docker-compose.yml
```

Backend checks:

```bash
cd backend
go vet ./...
go test -race -count=1 ./...
```

Frontend scripts:

```bash
cd frontend
npm run dev
npm run build
npm run typecheck:tests
npm run test
npm run lint
```

</details>

## License

[MIT](LICENSE)
