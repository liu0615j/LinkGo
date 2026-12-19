import Foundation
import NetworkExtension

// MARK: - libbox 接入点（协议隔离，骨架阶段未接真实内核）
//
// sing-box 内核以官方 libbox XCFramework 静态链接进 PacketTunnel
// 扩展。XCFramework 尚未获取、sing-box 版本尚未锁定，本文件用
// 协议把接入点隔离出来：PacketTunnelProvider 只依赖 TunnelEngine
// 协议，真实实现（LibboxEngineImpl）等 XCFramework 到位、按锁定
// 版本的生成头文件核对签名后再写。在此之前用 Stub 引擎，启动时
// 如实报错，不假装连通。
//
// 已 web 核对的 libbox 形态（2026-12-17，pkg.go.dev 各版本页）：
//   - Go 包 experimental/libbox，gomobile bind 产出 Libbox.xcframework；
//   - 全局初始化 Setup(options *SetupOptions) error，SetupOptions 含
//     BasePath/WorkingPath/TempPath 等（新版本另有 OOM killer 相关字段，
//     iOS 默认按 NetworkExtension 内存上限）；
//   - PlatformInterface 由宿主实现，核心回调 OpenTun(options TunOptions)
//     (int32, error)：宿主按 TunOptions（inet4/inet6 地址、DNS、MTU、
//     路由等）调 setTunnelNetworkSettings，返回 TUN 的 fd 给内核；
//     另有 AutoDetectInterfaceControl、接口监控、Wi-Fi 状态等回调，
//     随版本增减（1.13/1.14 有破坏性变更记录）；
//   - 服务生命周期：旧版本 NewService(configContent, platformInterface)
//     (*BoxService, error) + Start()/Close()；新版本转向
//     NewCommandServer(handler, platformInterface) + 命令客户端。
//     ——确切签名必须以锁定的 sing-box 版本生成的 ObjC 头文件为准，
//     不要凭本文或记忆写调用代码。
//   - 构建：官方 cmd/internal/build_libbox 驱动 gomobile（SagerNet 的
//     gomobile fork），Apple 目标带 with_low_memory（macOS 除外）、
//     with_dhcp，通用标签 with_gvisor/with_quic/with_wireguard/
//     with_utls/with_clash_api；不带 Naive/Cronet 大件（design.md §2.3）。
//     获取方式见 docs/ios-skeleton.md（自建 XCFramework 为主）。
//
// 内存纪律（扩展约 50MB 上限，超限被 jetsam 静默杀掉）：
//   - libbox 必须用 with_low_memory 构建；
//   - linkbridge ConfigureExtension 已设 Go 软上限 40MB +
//     SetGCPercent(50)（借家链经验），但那只管 linkbridge 自己的
//     Go 运行时；libbox 是另一个 Go 运行时，须另按其 SetupOptions
//     的 OOM/内存字段设置（待锁版本核对）；
//   - 规则集用二进制 .srs 并控规模、日志限量、FakeIP 池收紧；
//   - 真机压测（大流量/多连接/QUIC）是签名后必过项，未验证。

/// 内核请求建 TUN 时给宿主的参数（对应 libbox TunOptions 的子集，
/// 字段以锁定版本核对后增删）。地址/路由/DNS/MTU 由生成的
/// sing-box 配置决定，Swift 侧不写死。
struct TunRequest {
    var inet4Addresses: [String] = []   // 如 ["172.19.0.1/30"]（示例形态，非真实配置）
    var inet6Addresses: [String] = []
    var dnsServers: [String] = []
    var mtu: Int = 0                    // 0 = 用系统默认
    var includeDefaultRoute: Bool = true
}

/// 宿主（PacketTunnelProvider）实现：把 TunRequest 落成
/// NEPacketTunnelNetworkSettings 并 setTunnelNetworkSettings，
/// 成功后返回 TUN fd 给内核。
/// 注意：libbox 的 OpenTun 是同步回调，真实实现须用信号量等
/// setTunnelNetworkSettings 的 completion，并按官方 SFI 的做法
/// 取得 utun fd——这一步的确切写法待 XCFramework 到位后对照
/// sing-box-for-apple 源码核对，骨架阶段不编造。
protocol TunSettingsApplier: AnyObject {
    func applyTunSettings(_ request: TunRequest) throws -> Int32
}

/// 隧道引擎抽象。PacketTunnelProvider 只依赖本协议。
protocol TunnelEngine: AnyObject {
    /// 用 sing-box JSON 启动内核。阻塞/耗时，调用方放后台队列。
    /// 失败抛中文错误（NSError localizedDescription）。
    func start(configJSON: String, applier: TunSettingsApplier) throws
    func stop()
    var isRunning: Bool { get }
}

enum TunnelEngineError: LocalizedError {
    case libboxNotIntegrated
    case message(String)

    var errorDescription: String? {
        switch self {
        case .libboxNotIntegrated:
            return "内核还没接上（libbox XCFramework 待获取），暂时不能连接"
        case .message(let text):
            return text
        }
    }
}

/// 骨架 Stub：libbox 未接入时如实报错。
/// 接入步骤（docs/ios-skeleton.md 有清单）：
/// 1. 锁 sing-box 版本，自建 Libbox.xcframework 放 Frameworks/；
/// 2. 新建 LibboxEngineImpl: TunnelEngine，import Libbox，
///    按生成头文件实现 Setup + PlatformInterface（OpenTun 转
///    applier.applyTunSettings）+ 服务启停；
/// 3. PacketTunnelProvider 里把 Stub 换成 LibboxEngineImpl；
/// 4. 未签名编译 → 签名装机 → 真机清单逐项过。
final class StubTunnelEngine: TunnelEngine {
    private(set) var isRunning = false

    func start(configJSON: String, applier: TunSettingsApplier) throws {
        throw TunnelEngineError.libboxNotIntegrated
    }

    func stop() { isRunning = false }
}
