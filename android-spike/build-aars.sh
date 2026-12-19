#!/usr/bin/env bash
# 构建三份 AAR 做共存对比（arm64-v8a only，裁剪标签）：
# 1) libs/libbox.aar        官方 libbox 单独 bind
# 2) libs/linkgocore.aar    自有 Go 核心单独 bind
# 3) libs/libbox-merged.aar libbox + 自有核心一次 bind（推荐路径）
# 前置：vendor-src/sing-box 已克隆 v1.14.9、tools/sdk/ndk/28.0.13004108 已解压、
# .gopath/bin 已装 sagernet gomobile v0.1.13。获取命令见 docs/android-spike.md。
set -e
cd "$(dirname "$0")"
source ./env.sh
TAGS="with_gvisor,with_quic,with_wireguard,with_utls,with_clash_api,badlinkname,tfogo_checklinkname0"
# 官方 build_shared.LinkerFlags：缺 -checklinkname=0 链接必挂（os.checkPidfdOnce）
LDFLAGS="-X github.com/sagernet/sing-box/constant.Version=1.14.9 -X runtime.godebugDefault=multipathtcp=0,tlssha1=1 -checklinkname=0 -s -w -buildid="
mkdir -p libs logs

echo "== [1/3] libbox.aar =="
(cd vendor-src/sing-box && gomobile bind -v -o ../../libs/libbox.aar \
  -target=android/arm64 -androidapi 24 -javapkg=io.nekohasekai -libname=box \
  -trimpath -buildvcs=false -ldflags "$LDFLAGS" -tags "$TAGS" ./experimental/libbox) \
  > logs/libbox-bind.log 2>&1
ls -l libs/libbox.aar

echo "== [2/3] linkgocore.aar =="
(cd core && gomobile bind -v -o ../libs/linkgocore.aar \
  -target=android/arm64 -androidapi 24 -javapkg=com.liu0615j.linkgo \
  -libname=linkgocore -trimpath -buildvcs=false .) \
  > logs/linkgocore-bind.log 2>&1
ls -l libs/linkgocore.aar

echo "== [3/3] libbox-merged.aar =="
(cd merged && go mod tidy && gomobile bind -v -o ../libs/libbox-merged.aar \
  -target=android/arm64 -androidapi 24 -javapkg=io.nekohasekai -libname=box \
  -trimpath -buildvcs=false -ldflags "$LDFLAGS" -tags "$TAGS" \
  github.com/sagernet/sing-box/experimental/libbox linkgo/androidspike/core) \
  > logs/libbox-merged-bind.log 2>&1
ls -l libs/libbox-merged.aar
sha256sum libs/*.aar
