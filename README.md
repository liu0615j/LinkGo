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
- 邮箱：[0615liuj@gmail.com](mailto:0615liuj@gmail.com)

## 当前状态（2026-12-19，如实写）

| 平台 | 版本 | 状态 |
|---|---|---|
| Windows | 0.1.16 | 真机基本通：导入订阅、节点延迟、全局/规则连接、代理共享开关、大圆圈断开、退出恢复均已真机确认 |
| Android | 0.1.27 | 真机通过：全局连接、规则模式、代理共享。**规则模式目前是降级实现**（走法和全局一样，国内网站也走代理、可能慢一点，真分流尚未接入）。保活未验证；扫码导入、流量统计未接入。当前为 debug 签名试用包，非正式签名 |
| iOS | — | 代码骨架已就绪，**未签名、未编译验证、不能装机**。VPN 扩展须付费 Apple Developer 账号签名，开通前不能在 iPhone 上试 |

已知限制：

- 内核 sing-box 不支持 XHTTP、SSR 节点，导入时明示跳过并计数。
- Windows TUN 未接入；开机自启、自动连接、断开自动重连已实现但未真机确认。
- 安卓目前只构建 arm64-v8a。

## 功能

- 导入：订阅链接、Clash YAML、base64 节点列表、多行/单条节点链接；
  协议含 ss、vmess、vless、trojan、hysteria/hysteria2、tuic、anytls、
  socks5、http/https。不支持的节点明示跳过计数，不静默丢弃。
- 节点列表显示每个节点的延迟毫秒数，可一键测延迟、自动选最快或手动选。
- 模式：规则 / 全局 / 直连。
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
- `docs/` — 设计与各端说明（部分为开发期记录，状态以本 README 为准）。
- `THIRD_PARTY_NOTICES.md` — 第三方声明（sing-box 等）。

## 构建与测试

Go 核心测试（标准库，无第三方依赖）：

```bash
go vet ./...
go test ./... -count=1
```

Windows 单文件版打包：

```bash
packaging/build-windows.sh
```

安卓 AAR 需先按 `docs/android-spike.md` 克隆 sing-box v1.14.9 到
`android-spike/vendor-src/` 并准备 NDK/gomobile，再跑
`android-spike/build-aars.sh` 与 `android-spike/app/build.sh`。
AAR、二进制、缓存与签名文件不进仓库（见 `.gitignore`）。

## 许可证

本项目以 **GNU General Public License v3.0 or later** 开源（见 `LICENSE`）。
代理引擎 sing-box（SagerNet）同为 GPL-3.0-or-later 并带上游命名附加条款，
规则集数据为 GPL-3.0；详见 `THIRD_PARTY_NOTICES.md`。
本产品名为「链行 LinkGo」，与 SagerNet/sing-box 官方无关联。
