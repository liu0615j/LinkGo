# spike 构建环境（全部在 android-spike 目录内，不污染系统）
SPIKE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export JAVA_HOME="$HOME/workspace/tools/jdk"
export ANDROID_HOME="$HOME/workspace/tools/android-sdk"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
export ANDROID_NDK_HOME="$SPIKE/tools/sdk/ndk/28.0.13004108"
export NDK="$ANDROID_NDK_HOME"
export GOPATH="$SPIKE/.gopath"
export GOBIN="$SPIKE/.gopath/bin"
export GOCACHE="$SPIKE/.gocache"
export GOMODCACHE="$SPIKE/.gopath/pkg/mod"
export GOTOOLCHAIN=local
export CGO_ENABLED=1
# sing-box v1.14.9 锁 go 1.26：用 1.27.5 链接会报 invalid reference to os.checkPidfdOnce
if [ -d "$SPIKE/tools/go1.26" ]; then export GOROOT="$SPIKE/tools/go1.26"; fi
export PATH="${GOROOT:+$GOROOT/bin:}$GOBIN:$JAVA_HOME/bin:$PATH"
mkdir -p "$SPIKE/.tmp"
export TMPDIR="$SPIKE/.tmp"
export LANG=C.UTF-8
export JAVA_TOOL_OPTIONS="-Dfile.encoding=UTF-8"
