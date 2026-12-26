#!/bin/sh
# 构建 build/VivoNote.exe。需要 Go 与 Node。加参数 installer 时再生成安装程序，需要 Inno Setup 6。
set -e
cd "$(dirname "$0")"
(cd frontend && npm run build)
CGO_ENABLED=0 go build -trimpath -tags production -ldflags "-s -w -H windowsgui" -o build/VivoNote.exe .
ls -l build/VivoNote.exe
if [ "$1" = installer ]; then
  for d in "$LOCALAPPDATA/Programs/Inno Setup 6" "/c/Program Files (x86)/Inno Setup 6" "/c/Program Files/Inno Setup 6"; do
    [ -f "$d/ISCC.exe" ] && iscc="$d/ISCC.exe"
  done
  [ -n "$iscc" ] || { echo "没有找到 Inno Setup 6：winget install JRSoftware.InnoSetup" >&2; exit 1; }
  "$iscc" //Qp installer/VivoNote.iss
  ls -l build/VivoNote-Setup-*.exe
fi
