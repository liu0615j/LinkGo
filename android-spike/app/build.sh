#!/usr/bin/env bash
# 链行 LinkGo 安卓 spike 手工管线（无 Gradle，仿家链 build.sh 形态）：
# aapt2 编译/链接资源 -> javac -> d8 -> 组装 -> zipalign -> apksigner。
# 输入 AAR 默认 ../libs/libbox-merged.aar（libbox+自有核心合并 bind）；
# 可用 AAR=/path 覆盖（例如验证双 AAR 共存失败）。
# 签名：试用版用 debug 钥匙（build/debug.keystore，构建间保留），非正式固定签名，不能覆盖正式包。
set -e
cd "$(dirname "$0")"
SPIKE="$(cd .. && pwd)"
source "$SPIKE/env.sh"

SDK_ROOT="$ANDROID_HOME"
BUILD_TOOLS="$(ls -d "$SDK_ROOT"/build-tools/*/ | sort -V | tail -n 1)"
BUILD_TOOLS="${BUILD_TOOLS%/}"
ANDROID_JAR="$SDK_ROOT/platforms/android-34/android.jar"
AAR="${AAR:-$SPIKE/libs/libbox-merged.aar}"
[ -f "$AAR" ] || { echo "找不到 AAR：$AAR"; exit 1; }
# ZXing core（扫码导入，Apache-2.0）：jar 不进仓库，缺失时按
# 固定版本下载并校验 SHA256，不符立即停。
ZXING_JAR="libs/zxing-core-3.5.3.jar"
ZXING_SHA256="8d8064c1636fdaef7189dd9055c7d59950a8940a12f2293956446ec3c109fd82"
mkdir -p libs
if [ ! -f "$ZXING_JAR" ]; then
  curl -fL --retry 3 -o "$ZXING_JAR.part" \
    https://repo1.maven.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar
  mv "$ZXING_JAR.part" "$ZXING_JAR"
fi
[ "$(sha256sum "$ZXING_JAR" | awk '{print $1}')" = "$ZXING_SHA256" ] || {
  echo "错误：ZXing jar SHA256 不符，停止打包。"; exit 1; }
echo "== 使用 AAR：$AAR ($(stat -c%s "$AAR") 字节) =="

# 保留 debug 钥匙（覆盖安装同一签名），只清构建中间产物
mkdir -p build
[ -f build/debug.keystore ] && cp build/debug.keystore /tmp/linkgo-debug.keystore.bak
rm -rf build/gen build/classes build/dex build/aar build/lib build/res.zip build/base.apk build/unsigned.apk build/aligned.apk build/sources.txt build/classes.txt
[ -f /tmp/linkgo-debug.keystore.bak ] && cp /tmp/linkgo-debug.keystore.bak build/debug.keystore
mkdir -p build/gen build/classes build/dex build/aar build/lib/arm64-v8a
unzip -q -o "$AAR" -d build/aar
find build/aar -name '*.so' | sort
cp build/aar/jni/arm64-v8a/*.so build/lib/arm64-v8a/

echo "-- [1] aapt2 资源"
mkdir -p res/values
"$BUILD_TOOLS/aapt2" compile --dir res -o build/res.zip
"$BUILD_TOOLS/aapt2" link -o build/base.apk -I "$ANDROID_JAR" \
  --manifest AndroidManifest.xml --java build/gen -A assets \
  --min-sdk-version 24 --target-sdk-version 28 build/res.zip

echo "-- [2] javac"
find src build/gen -name '*.java' > build/sources.txt
javac -source 8 -target 8 -encoding UTF-8 \
  -cp "$ANDROID_JAR:build/aar/classes.jar:$ZXING_JAR" -d build/classes @build/sources.txt

echo "-- [3] d8"
find build/classes -name '*.class' > build/classes.txt
"$BUILD_TOOLS/d8" --lib "$ANDROID_JAR" --min-api 24 \
  --output build/dex @build/classes.txt build/aar/classes.jar "$ZXING_JAR"

echo "-- [4] 组装 APK"
cp build/base.apk build/unsigned.apk
(cd build/dex && zip -q ../unsigned.apk classes*.dex)
(cd build && zip -q unsigned.apk lib/arm64-v8a/*.so)

echo "-- [5] debug 签名（试用版，非正式固定签名）"
if [ ! -f build/debug.keystore ]; then
  keytool -genkeypair -keystore build/debug.keystore -storepass android \
    -keypass android -alias androiddebugkey -keyalg RSA -keysize 2048 \
    -validity 365 -dname "CN=LinkGo Trial Debug,O=LinkGo,C=CN" >/dev/null 2>&1
fi
"$BUILD_TOOLS/zipalign" -f -p 4 build/unsigned.apk build/aligned.apk
"$BUILD_TOOLS/apksigner" sign --ks build/debug.keystore --ks-pass pass:android \
  --key-pass pass:android --ks-key-alias androiddebugkey \
  --out build/LinkGo-Android-0.1.31-debug.apk build/aligned.apk
"$BUILD_TOOLS/apksigner" verify --print-certs build/LinkGo-Android-0.1.31-debug.apk | head -3
"$BUILD_TOOLS/aapt2" dump badging build/LinkGo-Android-0.1.31-debug.apk | head -3
ls -l build/LinkGo-Android-0.1.31-debug.apk
sha256sum build/LinkGo-Android-0.1.31-debug.apk
echo "== 完成：app/build/LinkGo-Android-0.1.31-debug.apk（debug 签名，未真机验证）=="
