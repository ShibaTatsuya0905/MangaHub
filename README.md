# MangaHub

Project Net-Centric Programming 

## Cấu trúc thư mục chính

- `cmd/catalog` & `cmd/backend`: Entrypoint khởi chạy dịch vụ
- `internal/catalog`: Store dữ liệu catalog và HTTP handler cho catalog
- `internal/backend/auth`: Xử lý hash mật khẩu và ký/xác thực token
- `internal/backend/grpcclient`: Client kết nối tới catalog service
- `internal/backend/httpapi`: HTTP API cho auth, manga và thư viện đọc truyện
- `internal/backend/db.go`: Quản lý kết nối và schema database
- `data/manga_seed.json`: Dữ liệu mẫu ban đầu
- `tests/integration_test.go`: Kiểm thử tích hợp luồng chính


