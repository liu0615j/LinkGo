# 第三方软件声明（THIRD_PARTY_NOTICES）

链行 LinkGo 使用下列第三方软件。分发本软件时，本文件须随包提供；
各组件的许可证原文以其官方仓库/压缩包内 LICENSE 为准。

## sing-box（代理引擎，独立子进程）

- 项目：sing-box，作者 SagerNet / nekohasekai。
- 锁定版本：**1.14.9**（官方 release：https://github.com/SagerNet/sing-box/releases/tag/v1.14.9 ）。
- 许可证：**GNU General Public License v3.0 or later（GPL-3.0-or-later）**，
  并带上游附加条款（见官方仓库 LICENSE 全文）。
- 使用方式（Windows/桌面原型）：官方二进制以独立子进程运行，
  本程序经配置文件与本地端口与其通信；随包分发时附带官方二进制与 LICENSE。
- 对应源代码获取方式：官方仓库 https://github.com/SagerNet/sing-box
  的 `v1.14.9` 标签即该二进制的对应源码；也可从上述 release 页获取。
  本项目不修改 sing-box 源码；若将来修改，修改后的完整对应源码须按 GPL 提供。
- 命名条款：本产品名为「链行 LinkGo」，不以 sing-box 名义命名、
  宣传或暗示与 SagerNet/sing-box 官方有关联；界面与文档中提及 sing-box
  仅为如实说明所用引擎及版本。
- 资产校验（2026-12-17 实测）：`sing-box-1.14.9-windows-amd64.zip`
  SHA256 `51fe912f6b357aca1863a747e9e521603c922fdc1557eecbef5f1271186c76f1`；
  `sing-box-1.14.9-linux-amd64.tar.gz`
  SHA256 `24cadd90f6907ea0c5786a7dd61a3bfc1aa6b6fd0c4455fcf8737b57f6018f33`。
  升级锁定版本时同步更新本文件与 docs/windows-prototype.md。

- Windows 单文件试用版（0.1.1 起）：官方 Windows 压缩包内的
  `sing-box.exe` 与 `libcronet.dll` 原样（不修改）gzip 内嵌在主程序里，
  第一次打开释放到数据目录 `engine/sing-box-1.14.9/` 并逐文件校验
  SHA256；官方 `LICENSE`（改名 `LICENSE-sing-box.txt`）与本声明一并
  内嵌释放到同一目录。`libcronet.dll` 是官方包内附的 Cronet 组件
  （上游为 Chromium 项目），随官方包原样分发，其许可证以 Chromium
  官方仓库为准；本项目不单独修改或再分发它的源码。
  打包脚本 `packaging/build-windows.sh` 下载官方包后先校验上表
  SHA256，不符即停，不使用来历不明的二进制。

> 说明：移动端以 libbox 静态嵌入分发，整个 App 已按 GPL-3.0-or-later
> 开源并提供对应源码（本仓库），与上游 GPL 义务一致。

## 规则集数据（随程序内嵌分发）

- geosite-cn / geoip-cn 规则集（.srs）自 0.1.3 起随程序内嵌
  （internal/rulesets/assets/；安卓 0.1.28 起同一份 .srs 另打进
  APK assets/rulesets/，连接时释放到 filesDir），第一次打开释放到数据目录
  rulesets/ 并校验 SHA256，生成配置用 type: local 本地规则集，
  首次连接不再联网下载。此前为运行时从远程下载。
- 来源（SagerNet 官方仓库 rule-set 分支，2026-12-18 下载实测）：
  - `geosite-cn.srs`（60,954 字节，SHA256
    `8b2890500fe029846c30f1e58f594ddd6fc75f75c4e887b04a52ef113a3f47fd`）：
    https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs
    仓库 https://github.com/SagerNet/sing-geosite
  - `geoip-cn.srs`（36,036 字节，SHA256
    `d6e50145ad38551756968453daa4477a4b8446870db93d4720fe1a2e5a390592`）：
    https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs
    仓库 https://github.com/SagerNet/sing-geoip
- 许可证：两仓库均为 **GNU General Public License v3.0**
  （仓库根 LICENSE）。本项目不修改规则集内容，原样内嵌分发；
  对应源代码即上述官方仓库。更新规则集时须重新下载、核对
  字节数与 SHA256，并同步更新 internal/rulesets 与本文件。
- 规则集只是分流数据（哪些域名/IP 算国内直连），不是节点或
  订阅，不含任何出口服务器。
- 本地规则集释放失败或调用方未传本地路径时，配置生成仍可回退
  远程 .srs 下载（地址明示、可更换或关闭，见 internal/singboxgen）。

## ZXing（安卓扫码导入）

- 项目：ZXing core，锁定版本 **3.5.3**，许可证 **Apache License 2.0**。
- 使用方式：安卓版扫码导入订阅/节点二维码时解码；jar 不进仓库，
  打包脚本 `android-spike/app/build.sh` 从 Maven Central 下载
  `com.google.zxing:core:3.5.3` 并校验 SHA256
  `8d8064c1636fdaef7189dd9055c7d59950a8940a12f2293956446ec3c109fd82`，
  不符即停。源码：https://github.com/zxing/zxing 。

## go-webview2（Windows 独立窗口）

- 项目：[jchv/go-webview2](https://github.com/jchv/go-webview2)，
  锁定版本 `v0.0.0-20260205173254-56598839c808`，许可证 **MIT**。
- 使用方式：Windows 版用系统 Microsoft WebView2 Runtime 在自己的
  独立窗口里显示面板，不打开 Edge 浏览器；WebView2 Runtime 是
  Windows 系统组件，不随包分发。依赖的
  [jchv/go-winloader](https://github.com/jchv/go-winloader)
  （`v0.0.0-20250406163304-c1995be93bd1`，MIT）与
  golang.org/x/sys（BSD-3-Clause）一并静态编入 Windows 版。

## 本项目自有代码

- 导入解析、配置生成、应用核心与面板为本项目自有代码。
  本项目整体以 GNU General Public License v3.0 or later 开源、免费分发
  （见仓库根 LICENSE）；移动端 libbox 静态嵌入分发时，整个 App 的对应
  源码即本仓库（sing-box 对应源码为其官方 v1.14.9 标签）。
