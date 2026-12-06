#!/bin/sh
# ساخت فایل‌های اجرایی برای ویندوز و لینوکس در پوشه‌ی dist
set -e
cd "$(dirname "$0")/.."
mkdir -p dist
for t in windows/amd64 linux/amd64 linux/arm64; do
  os=${t%/*}; arch=${t#*/}; ext=""; [ "$os" = windows ] && ext=".exe"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "dist/updater-$os-$arch$ext" .
done
ls -l dist
