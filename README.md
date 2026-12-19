# 📚 MangaHub — Multi-Protocol Manga Tracking System

<p align="center">
  <strong>IT096IU — Net-Centric Programming (Group 03)</strong><br/>
  Multi-protocol manga library &amp; real-time reading tracker built in Go.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.27.1-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27.1" />
  <img src="https://img.shields.io/badge/HTTP%20%2F%20WS-Gin%20%3A8080-008ECF?style=for-the-badge" alt="HTTP and WebSocket" />
  <img src="https://img.shields.io/badge/gRPC-Protobuf%20%3A9092-244C5A?style=for-the-badge&logo=grpc&logoColor=white" alt="gRPC" />
  <img src="https://img.shields.io/badge/TCP%20Sync-%3A9090-0F766E?style=for-the-badge" alt="TCP Sync" />
  <img src="https://img.shields.io/badge/UDP%20Alerts-%3A9091-6D28D9?style=for-the-badge" alt="UDP Alerts" />
  <img src="https://img.shields.io/badge/SQLite-3-003B57?style=for-the-badge&logo=sqlite&logoColor=white" alt="SQLite" />
</p>

---

## 👥 Team Members

| Role | Name | Student ID | Responsibilities |
| :--- | :--- | :--- | :--- |
| **Member 1** | **Trần Đức Mạnh** | `ITCSIU22303` | Catalog gRPC, SQLite, Auth, Gin HTTP API, Integration Tests |
| **Member 2** | **Lê Minh Tuấn** | `ITCSIU22161` | TCP, UDP, WebSocket Hubs, Backend Wiring, `tview` TUI, Protocol Tests |

---

## 🏗️ Architecture Overview

MangaHub consists of **three independently runnable Go processes** communicating over **HTTP REST, gRPC/Protobuf, TCP, UDP, and WebSocket**, with strict separation across **two SQLite databases**:

```text
  cmd/tui (Session A)        cmd/tui (Session B)
   HTTP | TCP | UDP | WS      HTTP | TCP | UDP | WS
        \_________|__________/
                  ▼
     cmd/backend (Single Go Process)
     • Gin HTTP + WebSocket (:8080)
     • TCP Sync Hub (:9090, \n-delimited JSON)
     • UDP Alert Server (:9091, best-effort datagrams)
     • SQLite: ./data/backend.db (users, user_library)
                  │
                  │ gRPC / Protobuf (127.0.0.1:9092, 3s TTL)
                  ▼
     cmd/catalog (Standalone Go Process)
     • gRPC Server (:9092)
     • SQLite: ./data/catalog.db (manga — 32 seeded entries)
```

---

## ✅ Prerequisites

- **Go 1.25+** *(verified on `go1.27.1`)*
- **C compiler (GCC)** with `CGO_ENABLED=1` *(required for `github.com/mattn/go-sqlite3` and `go test -race`)*
- **UTF-8 terminal** *(Windows Terminal recommended on Windows so `tview` renders borders and `F1`–`F5` keys cleanly; inside VS Code's terminal, enable **Send Keybindings To Shell**)*
- **`protoc` + `protoc-gen-go` + `protoc-gen-go-grpc`** *(optional — only needed if regenerating `proto/catalogpb/*.pb.go`)*

> No Docker, Redis, or external database server is required.

---

## 🔌 Ports & Services

| Process | Address | Protocol / Role | Owned SQLite DB |
| :--- | :--- | :--- | :--- |
| `cmd/catalog` | `127.0.0.1:9092` | gRPC Catalog Service (`SearchManga`, `GetManga`, `UpdateChapters`) | `./data/catalog.db` (`manga`) |
| `cmd/backend` | `127.0.0.1:8080` | Gin HTTP REST API & WebSocket Chat (`/ws`) | `./data/backend.db` (`users`, `user_library`) |
| `cmd/backend` | `127.0.0.1:9090` | TCP Progress Sync (`\n`-delimited JSON) | — |
| `cmd/backend` | `127.0.0.1:9091` | UDP New-Chapter Alerts (best-effort datagrams) | — |
| `cmd/tui` | Client | Interactive `tview` Terminal UI | — |

> Configuration defaults are built into `internal/config/config.go` and can be overridden via environment variables or a local `.env` file (see `.env.example`).

---

## 🚀 How to Run

### 1. Download dependencies *(first time only)*

```bash
go mod tidy
```

### 2. Start the 3 required Go processes *(open 3–4 separate terminals)*

**Terminal 1 — Standalone gRPC Catalog Service *(start first)***
```bash
go run ./cmd/catalog
```
> Automatically creates `./data/catalog.db` and imports **32 manga series** across *Shounen*, *Seinen*, *Shoujo*, and *Josei* genres from `./data/manga_seed.json` if the table is empty.

**Terminal 2 — Gin Backend (HTTP + WS + TCP + UDP)**
```bash
go run ./cmd/backend
```

**Terminal 3 — TUI Client A**
```bash
go run ./cmd/tui -session tui-A
```

**Terminal 4 — TUI Client B *(optional, for multi-session TCP/UDP/WebSocket demo)***
```bash
go run ./cmd/tui -session tui-B
```

### 3. *(Optional)* Regenerate gRPC stubs from `.proto`

```bash
protoc --go_out=. --go_opt=paths=source_relative \
       --go-grpc_out=. --go-grpc_opt=paths=source_relative \
       proto/catalogpb/catalog.proto
```

---

## 🎮 Demo Accounts & TUI Shortcuts

- **Demo accounts:** No accounts are hardcoded in the database. Register directly on the TUI **[Login / Register]** screen (e.g., `alice / password123` and `bob / password123`).
- **Admin chapter release token *(F4 Demo modal)*:** Defaults to `dev-admin-token` *(override with `ADMIN_TOKEN` in `.env`)*.

### Keyboard Navigation

| Key | Screen / Action |
| :--- | :--- |
| `F1` | **Catalog Browser & Details** (`HTTP → gRPC`), press `/` to search, `a` to add to library |
| `F2` | **My Library & Reading Progress** (`HTTP PUT → SQLite → TCP push` to other same-user sessions) |
| `F3` | **Live Discussion Rooms** (WebSocket with server-side room isolation) |
| `F4` | **UDP Alert Subscription & Demo Chapter Release** (`gRPC UpdateChapters → UDP broadcast`) |
| `F5` | **Connection Status**, `/api/health`, Logout, and Help |
| `Tab` | Switch focus |
| `Enter` | Submit / select |
| `Esc` | Close modal |
| `Ctrl+Q` | Quit |

---

## 🧪 Running Tests

```bash
go test -v -count=1 -race ./...
```

Runs unit and integration tests for `catalog`, `auth`, `httpapi` *(including `400`/`401`/`403`/`404`/`409`/`503` when the gRPC catalog stops)*, `tcp`, `udp`, `ws`, and end-to-end SQLite restart persistence.

---

## 📁 Project Structure

```text
MangaHub/
├── cmd/
│   ├── catalog/         # Standalone gRPC catalog service entrypoint
│   ├── backend/         # Multi-listener backend (HTTP, WS, TCP, UDP) entrypoint
│   └── tui/             # Interactive tview terminal UI entrypoint
├── proto/catalogpb/     # catalog.proto contract & generated gRPC Go stubs
├── internal/
│   ├── catalog/         # SQLite catalog store (manga), JSON seeding, gRPC server
│   ├── backend/         # SQLite store (users, user_library), auth (bcrypt + JWT),
│   │                    # grpcclient (3s deadline), httpapi (Gin + WS), tcp, udp, ws hubs
│   ├── tui/             # Networking client & tview terminal UI screens
│   ├── config/          # Shared environment configuration defaults
│   └── models/          # Shared JSON & event structs
├── data/                # manga_seed.json (32 series), schema_catalog.sql, schema_backend.sql
└── tests/               # End-to-end integration & restart-persistence tests
```

---

## ⚠️ Known Limitations

- **Best-effort UDP delivery:** Notifications are sent without ACK/retry; dead subscriber addresses remain until unsubscribe or backend restart.
- **Ephemeral chat history:** WebSocket messages are kept only in memory while clients are active and are not persisted across backend restarts.
- **No Redis caching (F07):** Optional Redis cache-aside is not implemented.
- **Plaintext local gRPC:** Internal gRPC runs without TLS (`insecure.NewCredentials()`), intended for local/trusted networks.