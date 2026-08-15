# Community Tool API - Evaluation Image

The service manages community tool inventory, loans, returns, statistics, and audit logs. It uses Go and SQLite and listens on port 8101.

## Build the evaluation image

```bash
./build_benzhi_docker.sh community-tool-eval linux/amd64
./build_benzhi_docker.sh community-tool-eval-arm64 linux/arm64
```

## Verify inside the container

```bash
go version
go build ./...
go test ./...
DB_PATH=/tmp/community.db go run .
```

The image starts in `bash` and contains the full Go toolchain and downloaded modules.
