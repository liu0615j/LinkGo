#!/usr/bin/env bash
# 链行 LinkGo Windows 单文件试用版打包。
#
# 为什么单文件：0.1.0 是 zip（LinkGo.exe + sing-box.exe + libcronet.dll），
# 2026-12-18 真机上用户在压缩包里直接双击 LinkGo.exe，Windows 只把这一个
# 文件解到临时目录，引擎不在旁边，连接必然失败。0.1.1 起把官方 sing-box
# 引擎 gzip 内嵌进 LinkGo.exe，第一次打开自动释放到数据目录并校验哈希，
# 用户只需下载一个 .exe 双击，不用解压、不用管几个文件放一起。
# 0.1.9 另把 geosite-cn/geoip-cn 规则集内嵌（internal/rulesets，
# 源码内嵌、无需本脚本下载），首次连接不联网下载规则集；订阅抓取
# 跟随 Windows 系统代理。
#
# 做什么：
#   1. 下载官方 sing-box Windows 包并校验 SHA256（不符立即停）；
#   2. 跑相关包测试 + vet（Linux 与 Windows 交叉，含内嵌构建标签）；
#   3. 把 sing-box.exe / libcronet.dll 压缩、LICENSE 与第三方声明放进
#      cmd/linkgo/assets/（构建后删除，不进源码），以
#      -tags linkgo_embed_engine 交叉编译单个 LinkGo exe。
#
# 二进制只进 .cache/packaging/；成品默认放 ~/workspace/your_files/。
# 用法：packaging/build-windows.sh
# 可调环境变量：GO / OUTPUT_DIR / SINGBOX_ZIP / SKIP_TESTS=1（正式发包不要跳）
set -euo pipefail

VERSION="0.1.21"
SINGBOX_VERSION="1.14.9"
SINGBOX_ASSET="sing-box-${SINGBOX_VERSION}-windows-amd64.zip"
SINGBOX_URL="https://github.com/SagerNet/sing-box/releases/download/v${SINGBOX_VERSION}/${SINGBOX_ASSET}"
# 官方包 SHA256（2026-12-17 实测，见 THIRD_PARTY_NOTICES.md）。
SINGBOX_SHA256="51fe912f6b357aca1863a747e9e521603c922fdc1557eecbef5f1271186c76f1"
# 解压后文件 SHA256，与 cmd/linkgo/engine_payload_embed.go 里写死的一致；
# 不符即停，避免内嵌了来历不明的引擎。
SINGBOX_EXE_SHA256="3b05bed4dcbfcaf2cea3de786486d8bcc0354582b104a31db67c3a7c27ff9b2c"
LIBCRONET_SHA256="605af9efeb8daeab3926f6c3f34e0f075edf31645e2952be2e2a5dca13a97fc2"
EXE_NAME="LinkGo-Windows-试用版-${VERSION}.exe"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

GO="${GO:-}"
if [ -z "$GO" ]; then
  if [ -x "$HOME/workspace/homeguardian-rewrite/tools/go/bin/go" ]; then
    GO="$HOME/workspace/homeguardian-rewrite/tools/go/bin/go"
  else
    GO="$(command -v go || true)"
  fi
fi
if [ -z "$GO" ] || [ ! -x "$GO" ]; then
  echo "找不到 Go 工具链，请用 GO=/path/to/go 指定" >&2
  exit 1
fi

CACHE="$ROOT/.cache/packaging"
OUTPUT_DIR="${OUTPUT_DIR:-$HOME/workspace/your_files}"
mkdir -p "$CACHE/tmp" "$OUTPUT_DIR"
export GOCACHE="$ROOT/.cache/go-build" GOPATH="$ROOT/.cache/gopath" \
  TMPDIR="$ROOT/.cache/tmp" GOTMPDIR="$ROOT/.cache/tmp" GOPROXY=off CGO_ENABLED=0

sha256_of() { sha256sum "$1" | awk '{print $1}'; }

# 版本一致性 + 不覆盖已有成品：AppVersion 与脚本 VERSION 不符、
# 或成品已存在时停下（避免覆盖已发出的版本或与并行发版撞车）。
APP_VERSION="$(grep -o 'const AppVersion = "[^"]*"' internal/appcore/appcore.go | head -1 | cut -d'"' -f2)"
if [ "$APP_VERSION" != "$VERSION" ]; then
  echo "错误：AppVersion=$APP_VERSION 与打包 VERSION=$VERSION 不符，停止。" >&2
  exit 1
fi
if [ -e "$OUTPUT_DIR/$EXE_NAME" ]; then
  echo "错误：成品已存在，不覆盖：$OUTPUT_DIR/$EXE_NAME" >&2
  exit 1
fi

# --- 1. 官方 sing-box 包：下载（或用现成的）+ 校验，不符即停 ---
ZIP_PATH="${SINGBOX_ZIP:-$CACHE/$SINGBOX_ASSET}"
if [ -n "${SINGBOX_ZIP:-}" ]; then
  echo "使用已提供的官方包：$ZIP_PATH"
elif [ -f "$ZIP_PATH" ]; then
  echo "使用缓存的官方包：$ZIP_PATH（仍校验哈希）"
else
  echo "下载官方 sing-box ${SINGBOX_VERSION} Windows 包：$SINGBOX_URL"
  curl -fL --retry 3 -o "$ZIP_PATH.part" "$SINGBOX_URL"
  mv "$ZIP_PATH.part" "$ZIP_PATH"
fi
ACTUAL_SHA="$(sha256_of "$ZIP_PATH")"
if [ "$ACTUAL_SHA" != "$SINGBOX_SHA256" ]; then
  echo "错误：官方包 SHA256 不符，停止打包，绝不使用。" >&2
  echo "  期望：$SINGBOX_SHA256" >&2
  echo "  实际：$ACTUAL_SHA" >&2
  exit 1
fi
echo "官方包 SHA256 校验通过：$ACTUAL_SHA"

EXTRACT_DIR="$CACHE/singbox-win"
rm -rf "$EXTRACT_DIR"
mkdir -p "$EXTRACT_DIR"
unzip -q -o "$ZIP_PATH" -d "$EXTRACT_DIR"
SINGBOX_DIR="$EXTRACT_DIR/sing-box-${SINGBOX_VERSION}-windows-amd64"
for f in sing-box.exe libcronet.dll LICENSE; do
  if [ ! -f "$SINGBOX_DIR/$f" ]; then
    echo "错误：官方包里缺 $f，停止打包。" >&2
    exit 1
  fi
done
[ "$(sha256_of "$SINGBOX_DIR/sing-box.exe")" = "$SINGBOX_EXE_SHA256" ] || {
  echo "错误：sing-box.exe SHA256 与内嵌校验值不符，停止。" >&2; exit 1; }
[ "$(sha256_of "$SINGBOX_DIR/libcronet.dll")" = "$LIBCRONET_SHA256" ] || {
  echo "错误：libcronet.dll SHA256 与内嵌校验值不符，停止。" >&2; exit 1; }
echo "官方包内容与单文件哈希校验通过：sing-box.exe、libcronet.dll、LICENSE"

# --- 2. 生成内嵌 assets（构建后删除）---
ASSETS="$ROOT/cmd/linkgo/assets"
cleanup_assets() { rm -rf "$ASSETS"; }
trap cleanup_assets EXIT
rm -rf "$ASSETS"
mkdir -p "$ASSETS"
gzip -9 -c "$SINGBOX_DIR/sing-box.exe" > "$ASSETS/sing-box.exe.gz"
gzip -9 -c "$SINGBOX_DIR/libcronet.dll" > "$ASSETS/libcronet.dll.gz"
cp "$SINGBOX_DIR/LICENSE" "$ASSETS/LICENSE-sing-box.txt"
cp THIRD_PARTY_NOTICES.md "$ASSETS/THIRD_PARTY_NOTICES.md"
# 自查：压缩件解开必须与官方文件逐字节一致。
gzip -dc "$ASSETS/sing-box.exe.gz" | sha256sum | grep -q "^$SINGBOX_EXE_SHA256" || {
  echo "错误：sing-box.exe.gz 解开哈希不符，停止。" >&2; exit 1; }
gzip -dc "$ASSETS/libcronet.dll.gz" | sha256sum | grep -q "^$LIBCRONET_SHA256" || {
  echo "错误：libcronet.dll.gz 解开哈希不符，停止。" >&2; exit 1; }

# --- 3. 面板同步检查 + 测试/vet ---
if ! cmp -s ui/panel.html cmd/linkgo/panel.html; then
  echo "错误：ui/panel.html 与 cmd/linkgo/panel.html 不一致，先同步复制再打包。" >&2
  exit 1
fi
if [ "${SKIP_TESTS:-0}" != "1" ]; then
  echo "跑相关包测试与 vet（Linux + Windows 交叉，含内嵌标签）…"
  "$GO" vet ./...
  "$GO" test ./... -count=1
  GOOS=windows GOARCH=amd64 "$GO" vet -tags linkgo_embed_engine ./...
else
  echo "SKIP_TESTS=1：跳过测试/vet（正式发包不要跳）"
fi

# --- 4. 交叉编译单文件 exe ---
EXE_OUT="$OUTPUT_DIR/$EXE_NAME"
echo "交叉编译单文件 $EXE_NAME（windows/amd64，引擎内嵌，版本 ${VERSION} 试用版）…"
# -H windowsgui：GUI 子系统，双击不弹黑色控制台窗口，只打开面板；
# 报错走弹窗+数据目录 linkgo-run.log（见 cmd/linkgo/main.go）。
GOOS=windows GOARCH=amd64 "$GO" build -trimpath -tags linkgo_embed_engine \
  -ldflags "-s -w -H windowsgui" -o "$EXE_OUT.part" ./cmd/linkgo
mv "$EXE_OUT.part" "$EXE_OUT"

echo
echo "打包完成：$EXE_OUT"
ls -l "$EXE_OUT"
echo "exe SHA256：$(sha256_of "$EXE_OUT")"
file "$EXE_OUT" || true
echo "提醒：未签名，SmartScreen 会弹「更多信息→仍要运行」；发给用户时附 SHA256 供核对。"
