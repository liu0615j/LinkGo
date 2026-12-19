import Darwin  // getsockopt/socklen_t（找 utun fd 用）
import Foundation
import NetworkExtension

// PacketTunnel 扩展入口：读 App Group 共享目录里主 App 生成的
// sing-box JSON，经 TunnelEngine 抽象起 libbox 内核；内核回调
// OpenTun 时由本类把 TunRequest 落成 NEPacketTunnelNetworkSettings。
//
// 骨架状态：libbox XCFramework 尚未获取，引擎是 Stub，
// startTunnel 会如实报错「内核还没接上」，不假装连通。
// 未签名、不能装机、未真机验证（无付费开发者账号）。
final class PacketTunnelProvider: NEPacketTunnelProvider, TunSettingsApplier {
    private var engine: TunnelEngine = StubTunnelEngine()
    // 接入 libbox 时换成 LibboxEngineImpl（见 Shared/LibboxEngine.swift
    // 的接入清单），本文件其余时序不变。

    override func startTunnel(options: [String: NSObject]?,
                              completionHandler: @escaping (Error?) -> Void) {
        SharedConfig.writeStatus(phase: "正在启动…", error: "")

        let configureError = GoBridge.configureExtension(dataDir: SharedConfig.dataDirPath())
        if !configureError.isEmpty {
            fail(configureError, completionHandler)
            return
        }
        let read = GoBridge.readSingBoxConfig()
        guard read["ok"] as? Bool == true,
              let configJSON = read["configJSON"] as? String,
              !configJSON.isEmpty else {
            fail(read["error"] as? String
                 ?? "还没有可用的连接配置，请先在主 App 导入节点",
                 completionHandler)
            return
        }

        // 内核启动耗时且 OpenTun 回调里要同步等 setTunnelNetworkSettings，
        // 放后台队列，避免堵住扩展主线程。
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            guard let self else {
                completionHandler(TunnelEngineError.message("扩展已释放"))
                return
            }
            do {
                SharedConfig.writeStatus(phase: "正在启动内核…", error: "")
                try self.engine.start(configJSON: configJSON, applier: self)
                SharedConfig.writeStatus(phase: "已连接", error: "")
                completionHandler(nil)
            } catch {
                let message = (error as? LocalizedError)?.errorDescription
                    ?? error.localizedDescription
                SharedConfig.writeStatus(phase: "连接失败", error: message)
                completionHandler(error)
            }
        }
    }

    override func stopTunnel(with reason: NEProviderStopReason,
                             completionHandler: @escaping () -> Void) {
        engine.stop()
        SharedConfig.writeStatus(phase: "未连接", error: "")
        completionHandler()
    }

    /// 主 App 可经 handleAppMessage 问扩展当前阶段（骨架：回 phase 文本）。
    override func handleAppMessage(_ messageData: Data,
                                   completionHandler: ((Data?) -> Void)?) {
        let phase = SharedConfig.defaults.string(forKey: SharedConfig.Key.phase) ?? ""
        completionHandler?(phase.data(using: .utf8))
    }

    private func fail(_ message: String, _ completionHandler: (Error?) -> Void) {
        SharedConfig.writeStatus(phase: "连接失败", error: message)
        completionHandler(TunnelEngineError.message(message))
    }

    // MARK: - TunSettingsApplier：libbox OpenTun 回调落点

    /// 把内核给的 TunRequest 落成系统隧道参数并同步等待完成，
    /// 成功后返回 utun 的 fd 给内核泵包。
    /// 地址/路由/DNS/MTU 全部来自生成的 sing-box 配置（经 TunRequest
    /// 传入），Swift 侧不写死节点或 DNS。
    func applyTunSettings(_ request: TunRequest) throws -> Int32 {
        let settings = NEPacketTunnelNetworkSettings(
            tunnelRemoteAddress: remoteAddress(for: request))

        if !request.inet4Addresses.isEmpty {
            let parsed = request.inet4Addresses.compactMap(parseIPv4CIDR)
            if !parsed.isEmpty {
                let ipv4 = NEIPv4Settings(addresses: parsed.map(\.address),
                                          subnetMasks: parsed.map(\.mask))
                if request.includeDefaultRoute {
                    ipv4.includedRoutes = [NEIPv4Route.default()]
                }
                settings.ipv4Settings = ipv4
            }
        }
        if !request.inet6Addresses.isEmpty {
            let parsed = request.inet6Addresses.compactMap(parseIPv6CIDR)
            if !parsed.isEmpty {
                let ipv6 = NEIPv6Settings(
                    addresses: parsed.map(\.address),
                    networkPrefixLengths: parsed.map { NSNumber(value: $0.prefix) })
                if request.includeDefaultRoute {
                    ipv6.includedRoutes = [NEIPv6Route.default()]
                }
                settings.ipv6Settings = ipv6
            }
        }
        if !request.dnsServers.isEmpty {
            let dns = NEDNSSettings(servers: request.dnsServers)
            // 全部域名走隧道 DNS，防泄漏；具体解析分流在 sing-box
            // 配置的 dns 段里（直连/远程），这里只把查询送进隧道。
            dns.matchDomains = [""]
            settings.dnsSettings = dns
        }
        if request.mtu > 0 {
            settings.mtu = NSNumber(value: request.mtu)
        }

        // libbox OpenTun 是同步回调：用信号量等系统回调。
        // 待核对：真实 libbox 的回调线程与超时要求以锁定版本为准。
        let semaphore = DispatchSemaphore(value: 0)
        var applyError: Error?
        setTunnelNetworkSettings(settings) { error in
            applyError = error
            semaphore.signal()
        }
        semaphore.wait()
        if let applyError {
            throw TunnelEngineError.message(
                "设置隧道参数失败：\(applyError.localizedDescription)")
        }
        guard let fd = Self.findUtunFD() else {
            throw TunnelEngineError.message("没找到 utun 接口，隧道建立失败")
        }
        return fd
    }

    /// tunnelRemoteAddress 只是系统展示/路由锚点，真实出口在
    /// sing-box 配置里。待核对：libbox TunOptions 是否提供该值，
    /// 接入时以锁定版本与官方 SFI 做法为准；骨架用 TUN 网关地址。
    private func remoteAddress(for request: TunRequest) -> String {
        if let first = request.inet4Addresses.first,
           let parsed = parseIPv4CIDR(first) {
            return parsed.address
        }
        return "127.0.0.1"
    }

    private func parseIPv4CIDR(_ cidr: String) -> (address: String, mask: String)? {
        let parts = cidr.split(separator: "/")
        guard parts.count == 2, let prefix = Int(parts[1]),
              (0...32).contains(prefix) else { return nil }
        let maskValue: UInt32 = prefix == 0 ? 0 : UInt32.max << (32 - prefix)
        let mask = [24, 16, 8, 0].map { String((maskValue >> $0) & 0xff) }
            .joined(separator: ".")
        return (String(parts[0]), mask)
    }

    private func parseIPv6CIDR(_ cidr: String) -> (address: String, prefix: Int)? {
        let parts = cidr.split(separator: "/")
        guard parts.count == 2, let prefix = Int(parts[1]),
              (0...128).contains(prefix) else { return nil }
        return (String(parts[0]), prefix)
    }

    /// 找 utun 的文件描述符：遍历 fd，用 getsockopt(SYSPROTO_CONTROL,
    /// UTUN_OPT_IFNAME) 问接口名，utun 开头即是。
    /// 待核对：这是社区通行做法，接入 libbox 时对照官方
    /// sing-box-for-apple 的实现确认（常量值/遍历上限/失败处理）。
    private static func findUtunFD() -> Int32? {
        let sysprotoControl: Int32 = 2   // SYSPROTO_CONTROL
        let utunOptIfname: Int32 = 2     // UTUN_OPT_IFNAME
        for fd in Int32(0)..<Int32(1024) {
            var name = [CChar](repeating: 0, count: 64)
            var length = socklen_t(name.count)
            let result = getsockopt(fd, sysprotoControl, utunOptIfname,
                                    &name, &length)
            if result == 0 {
                let ifname = String(cString: name)
                if ifname.hasPrefix("utun") {
                    return fd
                }
            }
        }
        return nil
    }
}
