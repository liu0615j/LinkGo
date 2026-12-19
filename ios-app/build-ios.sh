#!/usr/bin/env bash
# 链行 LinkGo（工作名）iOS 构建：gomobile 打 linkbridge XCFramework
# + 检查 libbox XCFramework + XcodeGen 生成工程 + xcodebuild 未签名编译。
# 必须在 macOS + Xcode 上跑；只验编译，不产出可装包。
# 签名装真机/TestFlight 见 docs/ios-skeleton.md 清单（须付费开发者账号）。
set -euo pipefail

cd "$(dirname "$0")/.."   # 仓库根（proxy-client/）
ROOT="$(pwd)"

if [ "$(uname)" != "Darwin" ]; then
  echo "错误：iOS 构建需要 macOS + Xcode（本机是 $(uname)）。" >&2
  echo "Linux 上只能交叉编译 Go 桥接验证：GOOS=ios GOARCH=arm64 CGO_ENABLED=0 go build ./linkbridge/" >&2
  exit 1
fi
command -v go >/dev/null || { echo "缺 Go：brew install go" >&2; exit 1; }
command -v xcodebuild >/dev/null || { echo "缺 Xcode：从 App Store 安装后打开一次" >&2; exit 1; }
# 只有 Command Line Tools 时 xcodebuild 是个报错的桩，提前拦下说清。
xcodebuild -version >/dev/null 2>&1 || { echo "xcodebuild 不可用：装完整 Xcode 并 sudo xcode-select -s /Applications/Xcode.app" >&2; exit 1; }
xcodebuild -version | head -n 1
if ! command -v gomobile >/dev/null; then
  echo "安装 gomobile…"
  go install golang.org/x/mobile/cmd/gomobile@latest
  export PATH="$PATH:$(go env GOPATH)/bin"
fi
if ! command -v xcodegen >/dev/null; then
  echo "缺 XcodeGen：brew install xcodegen" >&2
  exit 1
fi

# gomobile 要求 x/mobile 在当前模块（go.mod）里。本项目 go.mod
# 目前无第三方依赖，临时加入 x/mobile、脚本退出时还原，不污染仓库。
# 版本未锁定（@latest）：正式构建前须锁版本并记录，见 docs/ios-skeleton.md。
# 上次异常退出留下的备份在时拒绝覆盖，避免把已改的 go.mod 当原件还原。
if [ -e go.mod.bak-iosbuild ] || [ -e go.sum.bak-iosbuild ]; then
  echo "错误：发现上次构建残留的 go.mod.bak-iosbuild/go.sum.bak-iosbuild，先人工核对 go.mod/go.sum 并删备份再跑。" >&2
  exit 1
fi
cp go.mod go.mod.bak-iosbuild
had_go_sum=0
if [ -f go.sum ]; then cp go.sum go.sum.bak-iosbuild; had_go_sum=1; fi
restore_go_mod() {
  mv -f go.mod.bak-iosbuild go.mod
  if [ "$had_go_sum" = 1 ]; then mv -f go.sum.bak-iosbuild go.sum; else rm -f go.sum; fi
}
trap restore_go_mod EXIT
go get golang.org/x/mobile/bind@latest
go get -tool golang.org/x/mobile/cmd/gobind@latest
if ! command -v gobind >/dev/null; then
  go install golang.org/x/mobile/cmd/gobind@latest
fi
# gomobile 运行时要找 gobind：无条件把 GOPATH/bin 加进 PATH
# （gomobile 本就装在那里但不在 PATH 时上面 command -v 会误判）。
export PATH="$PATH:$(go env GOPATH)/bin"
# gomobile 首次使用需 init（准备 Android/iOS 工具链缓存），重复跑无害。
gomobile init

echo "gomobile bind linkbridge（ios + iossimulator）…"
mkdir -p ios-app/Frameworks
gomobile bind -target=ios,iossimulator -iosversion=16.0 \
  -o ios-app/Frameworks/Linkbridge.xcframework \
  ./linkbridge

# libbox 是 sing-box 官方内核 XCFramework，不在本仓库内、未获取。
# 缺件明确报错停下，不产出假包。获取方式（自建为主，须锁版本、
# with_low_memory 等标签）见 docs/ios-skeleton.md。
if [ ! -d ios-app/Frameworks/Libbox.xcframework ]; then
  echo "错误：缺 ios-app/Frameworks/Libbox.xcframework（sing-box libbox 内核）。" >&2
  echo "linkbridge 已打包成功，但没有 libbox 扩展链接不过、也跑不了隧道。" >&2
  echo "获取方式与构建标签见 docs/ios-skeleton.md「libbox XCFramework」一节；" >&2
  echo "放到 ios-app/Frameworks/Libbox.xcframework 后重跑本脚本。" >&2
  exit 1
fi

echo "xcodegen generate…"
(cd ios-app && xcodegen generate)

echo "xcodebuild 未签名编译…"
# CODE_SIGNING_REQUIRED=NO 与空 CODE_SIGN_IDENTITY 配套：只关
# ALLOWED 时带 entitlements 的 target 在部分 Xcode 版本仍尝试签名。
# 产物是未签名 .app（在 DerivedData 里），不是 IPA、装不了机，
# 本脚本不打包、不导出，免得被误当可安装包分发。
xcodebuild \
  -project ios-app/LinkGo.xcodeproj \
  -scheme LinkGo \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  CODE_SIGNING_ALLOWED=NO \
  CODE_SIGNING_REQUIRED=NO \
  CODE_SIGN_IDENTITY="" \
  build

echo "完成：未签名编译通过（产物未签名、不能装机、不是 IPA）。装真机需要付费开发者账号签名，见 docs/ios-skeleton.md。"
