#!/bin/sh
# 构建 build/VivoNote.exe。需要 Go 与 Node。
set -e
cd "$(dirname "$0")"
(cd frontend && npm run build)
CGO_ENABLED=0 go build -trimpath -tags production -ldflags "-s -w -H windowsgui" -o build/VivoNote.exe .
ls -l build/VivoNote.exe
