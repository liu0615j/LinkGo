# 链行 LinkGo

![链行 LinkGo 图标](assets/app-icon-1024.png)

全功能代理客户端，目标三端：Windows / Android / iOS。
**开源、免费**，许可证 GPL-3.0-or-later（见 `LICENSE`）。

**软件里绝不内置任何真实节点或订阅**，所有节点都由用户自己导入
（订阅链接、Clash YAML、节点链接等）。不导入就连不了。
仓库和测试里只有假数据（example.com、假 UUID/密码）。
不使用谷歌登录，不设后台，不收集用户数据。

## 联系方式

- Telegram：[@liu0615l](https://t.me/liu0615l)
- 客服机器人：[链行客服 @lianxing0615bot](https://t.me/lianxing0615bot)（自动回复下载地址、常见问题）
- 免费工具箱：[链行工具箱](https://lianxing-tools-0615.pages.dev/)（节点转换、二维码生成、图片压缩等，本地处理不上传）
- 邮箱：[0615liuj@gmail.com](mailto:0615liuj@gmail.com)

## 下载试用版

最新已发布试用版在 [Release v0.1.39](https://github.com/liu0615j/LinkGo/releases/tag/v0.1.39) 里下载（安卓 0.1.37、Windows 0.1.28 独立窗口版）。
软件不内置节点，下载后需要自己导入订阅或节点才能连接。

- Windows 0.1.28：双击 `.exe` 打开自己的独立窗口显示面板，不再用 Edge 打开，窗口里没有地址栏、搜索框、头像和热搜；默认窗口 460×640（宽度再减少三分之一、高度不变），可拖四边和右下角调整，内容跟着变窄不溢出、没有横向滚动条，底部四标签完整显示，并记住上次窗口大小和位置；未签名，Windows 弹出 SmartScreen 时点「更多信息 → 仍要运行」；弹出「打开文件 - 安全警告 / 未知发布者」时，去掉「打开此文件前总是询问」的勾再点「运行」，以后就不会每次都问。关窗口时选「是」退出、选「否」隐藏后台继续连接；也可走面板「设置 → 退出程序」。覆盖升级仍用原数据目录，原来的订阅、节点和设置保留。
- Android 0.1.37：安装 `.apk`（arm64-v8a）；首页大圆圈开关，点圆圈连接/断开、连上变绿；当前为 debug 签名试用包，非正式签名，可覆盖旧版安装。
- iOS：暂无可安装包，见下方状态。

## 当前状态（2026-12-31，如实写）

| 平台 | 版本 | 状态 |
|---|---|---|
| Windows | 0.1.28 | 无黑色控制台窗口（GUI 子系统），双击打开独立窗口面板（WebView2，不打开 Edge，没有地址栏/搜索框/头像/热搜），默认 460×640 窄窗口（高度不变），可拖四边/右下角调整、最小 420×440，内容自动缩放不溢出、无横向滚动条，底部四标签完整显示，并记住上次大小和位置；关窗口可选退出或隐藏后台继续连接，重复双击唤回窗口；旧版运行时双击新版会先问清再接管，数据目录不变、节点和设置保留。连接中导入第二条订阅会自动换路，并兼容 edgetunnel 等现成 Worker 订阅返回的 v2rayN / sing-box / SIP008 等格式，已真机确认第二条订阅能导入。独立窗口待 Windows 真机确认 |
| Android | 0.1.37 | 首页大圆圈开关（点圆圈连接/断开、连上变绿）；订阅分组默认收起、点行展开子节点，右边刷新按钮更新，长按菜单测试/更新/删除；节点一行显示小彩点、名字、协议和右边延迟，选中节点左边有小橙点。保活未验证；流量统计未接入；订阅流量头安卓暂不显示。当前为 debug 签名试用包，非正式签名 |
| iOS | — | 代码骨架已就绪，**未签名、未编译验证、不能装机**。VPN 扩展须付费 Apple Developer 账号签名，开通前不能在 iPhone 上试 |

已知限制：

- 内核 sing-box 不支持 XHTTP、SSR 节点，导入时明示跳过并计数。
- Windows TUN 未接入；开机自启、自动连接、断开自动重连已实现但未真机确认。
- 安卓目前只构建 arm64-v8a。

## 功能

- 导入：订阅链接、Clash YAML、sing-box / SIP008 JSON、base64 节点列表、多行/单条节点链接、Surge 类节点行；安卓另可扫码导入（扫到的内容不显示、不进日志）；
  协议含 ss、vmess、vless、trojan、hysteria/hysteria2、tuic、anytls、
  socks5、http/https。不支持的节点明示跳过计数，不静默丢弃。
- 节点列表显示每个节点的延迟毫秒数（<300ms 绿、<800ms 橙、≥800ms 红），可一键测延迟、自动选最快或手动选。
- 订阅/手动导入按条管理：每条一行（左边箭头、右边刷新按钮），点击折叠/展开子节点，默认收起并记住展开状态；长按（电脑右键）菜单可测试延迟、更新订阅、删除（红色、删前确认）。只显示域名，流量/到期订阅响应头有才显示。导入新订阅不覆盖旧的，同一链接重复导入刷新那一条。
- 模式：规则（国内域名/IP 直连、国外走代理，DNS 同步分流）/ 全局 / 直连。
- 局域网代理共享：默认关闭、不用密码、只允许局域网私有网段；
  只在自己家 Wi-Fi 打开，公共 Wi-Fi 不要开。
- 界面：首页 / 配置 / 数据 / 设置四标签，白底黑字。

## 目录

- `internal/configimport/` — 配置导入核心（Go）：订阅抓取、格式识别、节点解析。
- `internal/singboxgen/` — 中立模型 → sing-box JSON 配置生成。
- `internal/rulesets/` — 内嵌 geosite-cn/geoip-cn 规则集（.srs，SagerNet 官方，GPL-3.0）。
- `internal/appcore/` + `cmd/linkgo/` — Windows 应用核心与入口（面板、系统代理、引擎子进程）。
- `ui/panel.html` — 四标签面板（与 `cmd/linkgo/panel.html` 须保持一致）。
- `android-spike/` — 安卓端（Java 界面 + libbox 合并 bind 的 Go 核心在 `core/`、`merged/`）。
- `ios-app/` + `linkbridge/` — iOS 双 target 骨架与 Go 桥接（未签名不能装机）。
- `assets/` — 正式图标（白底蓝线小火箭）与派生脚本。
- `packaging/` — Windows 单文件打包脚本（下载官方 sing-box 并校验 SHA256、引擎内嵌）。
- `THIRD_PARTY_NOTICES.md` — 第三方声明（sing-box 等）。

## 构建与测试

Go 核心测试（Windows 独立窗口用 go-webview2，见 THIRD_PARTY_NOTICES.md）：

```bash
go vet ./...
go test ./... -count=1
```

Windows 单文件版打包：

```bash
packaging/build-windows.sh
```

安卓 AAR 需先克隆 sing-box v1.14.9 到
`android-spike/vendor-src/` 并准备 NDK/gomobile，再跑
`android-spike/build-aars.sh` 与 `android-spike/app/build.sh`。
AAR、二进制、缓存与签名文件不进仓库（见 `.gitignore`）。

## 许可证

本项目以 **GNU General Public License v3.0 or later** 开源（见 `LICENSE`）。
代理引擎 sing-box（SagerNet）同为 GPL-3.0-or-later 并带上游命名附加条款，
规则集数据为 GPL-3.0；详见 `THIRD_PARTY_NOTICES.md`。
本产品名为「链行 LinkGo」，与 SagerNet/sing-box 官方无关联。
