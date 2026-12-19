import Foundation
import NetworkExtension

/// 节点列表展示项（不含凭据，来自 GoBridge.listNodes）。
/// 已导入来源展示项（脱敏：订阅只显示域名，不含完整链接）。
struct SourceItem: Identifiable, Equatable {
    var id: String
    var kind: String
    var label: String
    var nodeCount: Int
    var upload: Int64 = 0
    var download: Int64 = 0
    var total: Int64 = 0
    var expire: Int64 = 0
}

struct NodeItem: Identifiable, Equatable {
    var name: String
    var `protocol`: String
    var server: String
    var port: Int
    var sourceId: String = ""
    var id: String { sourceId + "/" + name }
}

// 主 App 侧状态与隧道管理：
// - 经 GoBridge（gomobile linkbridge）做导入/生成/选节点/模式；
// - 经 NETunnelProviderManager 启停 PacketTunnel 扩展；
// - 轮询扩展写进 App Group defaults 的阶段/错误。
// 无账号、无登录、无后台：打开即导入使用。
// 真正的隧道与 sing-box 内核（libbox）只在扩展进程跑，
// libbox 尚未接入（见 Shared/LibboxEngine.swift），连接会如实报错。
@MainActor
final class TunnelManager: ObservableObject {
    @Published var vpnStatus: NEVPNStatus = .invalid
    @Published var phase = ""
    @Published var lastError = ""
    @Published var busy = false
    @Published var importMessage = ""

    @Published var hasProfile = false
    @Published var profileName = ""
    @Published var nodeCount = 0
    @Published var skippedCount = 0
    @Published var mode = "rule"
    @Published var selectedNode = ""
    @Published var nodes: [NodeItem] = []
    @Published var sources: [SourceItem] = []
    @Published var generatedNodeCount = 0
    @Published var generateSkippedCount = 0

    private var manager: NETunnelProviderManager?
    private var statusTimer: Timer?
    private var observer: NSObjectProtocol?

    var isOn: Bool {
        vpnStatus == .connected || vpnStatus == .connecting || vpnStatus == .reasserting
    }

    var statusText: String {
        switch vpnStatus {
        case .connected: return "已连接"
        case .connecting: return "正在连接…"
        case .reasserting: return "正在重连…"
        case .disconnecting: return "正在断开…"
        case .disconnected, .invalid: return "未连接"
        @unknown default: return "未连接"
        }
    }

    init() {
        let err = GoBridge.configure(dataDir: SharedConfig.dataDirPath())
        if !err.isEmpty { lastError = err }
        refresh()
        loadManager()
        startPolling()
    }

    deinit {
        statusTimer?.invalidate()
        if let observer {
            NotificationCenter.default.removeObserver(observer)
        }
    }

    // MARK: - 本地状态（导入/节点/模式，读 Go 核心）

    func refresh() {
        let st = GoBridge.status()
        hasProfile = st["hasProfile"] as? Bool ?? false
        profileName = st["profileName"] as? String ?? ""
        nodeCount = st["nodeCount"] as? Int ?? 0
        skippedCount = st["skippedCount"] as? Int ?? 0
        mode = st["mode"] as? String ?? "rule"
        selectedNode = st["selectedNode"] as? String ?? ""
        generatedNodeCount = st["generatedNodeCount"] as? Int ?? 0
        generateSkippedCount = st["generateSkippedCount"] as? Int ?? 0
        let rawSources = st["sources"] as? [[String: Any]] ?? []
        sources = rawSources.map {
            SourceItem(id: $0["id"] as? String ?? "",
                       kind: $0["kind"] as? String ?? "manual",
                       label: $0["label"] as? String ?? "",
                       nodeCount: $0["nodeCount"] as? Int ?? 0,
                       upload: ($0["upload"] as? NSNumber)?.int64Value ?? 0,
                       download: ($0["download"] as? NSNumber)?.int64Value ?? 0,
                       total: ($0["total"] as? NSNumber)?.int64Value ?? 0,
                       expire: ($0["expire"] as? NSNumber)?.int64Value ?? 0)
        }
        let list = GoBridge.listNodes()
        let raw = list["nodes"] as? [[String: Any]] ?? []
        nodes = raw.map {
            NodeItem(name: $0["name"] as? String ?? "",
                     protocol: $0["protocol"] as? String ?? "",
                     server: $0["server"] as? String ?? "",
                     port: $0["port"] as? Int ?? 0,
                     sourceId: $0["sourceId"] as? String ?? "")
        }
    }

    /// 导入粘贴内容（订阅内容/分享链接/Clash YAML 自动识别）。
    func importContent(name: String, content: String) {
        runBusy {
            GoBridge.importContent(name: name, content: content)
        } done: { [weak self] result in
            self?.applyImportResult(result)
        }
    }

    /// 抓取客户自己填写的订阅链接（只访问客户填的 URL）。
    func importSubscription(url: String) {
        runBusy {
            GoBridge.importSubscription(url: url)
        } done: { [weak self] result in
            self?.applyImportResult(result)
        }
    }

    private func applyImportResult(_ result: [String: Any]) {
        refresh()
        if result["ok"] as? Bool == true {
            let count = result["nodeCount"] as? Int ?? 0
            let skipped = result["skippedCount"] as? Int ?? 0
            importMessage = skipped > 0
                ? "导入成功：\(count) 个节点，\(skipped) 条无法识别已跳过"
                : "导入成功：\(count) 个节点"
            lastError = ""
        } else {
            importMessage = ""
            lastError = result["error"] as? String ?? "导入失败，请检查内容"
        }
    }

    /// 删除一条订阅/手动导入；连接中删除先断开，删完可重新连接。
    func deleteSource(_ id: String) {
        if isOn { stop() }
        lastError = GoBridge.deleteSource(id: id)
        importMessage = lastError.isEmpty ? "已删除" : ""
        refresh()
    }

    /// 长按菜单「更新订阅」：重新抓取刷新这一条。
    func updateSource(_ id: String) {
        runBusy {
            GoBridge.updateSource(id: id)
        } done: { [weak self] result in
            self?.applyImportResult(result)
        }
    }

    func clearProfile() {
        if isOn { stop() }
        lastError = GoBridge.clearProfile()
        importMessage = ""
        refresh()
    }

    func setMode(_ newMode: String) {
        let err = GoBridge.setMode(newMode)
        lastError = err
        refresh()
        if err.isEmpty && isOn {
            importMessage = "模式已保存，断开后重新连接生效"
        }
    }

    func selectNode(_ name: String) {
        let err = GoBridge.selectNode(name)
        lastError = err
        refresh()
        if err.isEmpty && isOn {
            importMessage = "节点已保存，断开后重新连接生效"
        }
    }

    // MARK: - 隧道启停

    /// 连接：先在主 App 生成 sing-box 配置写进共享目录，
    /// 再让系统启动 PacketTunnel 扩展读它起内核。
    func start() {
        guard hasProfile else {
            lastError = "还没有节点：链行不内置节点，请先到「配置」页导入你自己的订阅或节点链接"
            return
        }
        lastError = ""
        importMessage = ""
        busy = true
        SharedConfig.writeStatus(phase: "正在生成配置…", error: "")
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let result = GoBridge.generateSingBox()
            DispatchQueue.main.async {
                guard let self else { return }
                self.busy = false
                self.refresh()
                guard result["ok"] as? Bool == true else {
                    self.lastError = result["error"] as? String ?? "生成配置失败"
                    return
                }
                let skipped = (result["skipped"] as? [[String: Any]])?.count ?? 0
                if skipped > 0 {
                    self.importMessage = "\(skipped) 个节点内核不支持已跳过（详情见「数据」页）"
                }
                self.ensureManager { manager, err in
                    if let err {
                        self.lastError = err
                        return
                    }
                    guard let manager else { return }
                    SharedConfig.writeStatus(phase: "正在连接…", error: "")
                    do {
                        try manager.connection.startVPNTunnel()
                    } catch {
                        self.lastError = "启动连接失败：\(error.localizedDescription)"
                    }
                }
            }
        }
    }

    func stop() {
        manager?.connection.stopVPNTunnel()
    }

    // MARK: - NETunnelProviderManager 加载/保存

    private func loadManager() {
        NETunnelProviderManager.loadAllFromPreferences { [weak self] managers, _ in
            DispatchQueue.main.async {
                guard let self else { return }
                self.manager = managers?.first {
                    ($0.protocolConfiguration as? NETunnelProviderProtocol)?
                        .providerBundleIdentifier == SharedConfig.tunnelBundleID
                }
                self.observeStatus()
                self.syncVPNStatus()
            }
        }
    }

    private func ensureManager(completion: @escaping (NETunnelProviderManager?, String?) -> Void) {
        let manager = self.manager ?? NETunnelProviderManager()
        let proto = NETunnelProviderProtocol()
        proto.providerBundleIdentifier = SharedConfig.tunnelBundleID
        // serverAddress 只是系统 VPN 列表里的展示地址，
        // 真实节点地址在共享目录的 sing-box 配置里。
        proto.serverAddress = "LinkGo"
        proto.providerConfiguration = ["dataDir": SharedConfig.dataDirPath()]
        manager.protocolConfiguration = proto
        manager.localizedDescription = "链行"
        manager.isEnabled = true
        // 按需连接（随 Wi-Fi/蜂窝自动启停）二期再评估，骨架不开。
        manager.isOnDemandEnabled = false
        manager.saveToPreferences { [weak self] error in
            DispatchQueue.main.async {
                guard let self else { return }
                if let error {
                    completion(nil, "保存 VPN 配置失败：\(error.localizedDescription)")
                    return
                }
                // 保存后必须重新加载，connection 才是可用的。
                manager.loadFromPreferences { loadError in
                    DispatchQueue.main.async {
                        if let loadError {
                            completion(nil, "加载 VPN 配置失败：\(loadError.localizedDescription)")
                            return
                        }
                        self.manager = manager
                        self.observeStatus()
                        completion(manager, nil)
                    }
                }
            }
        }
    }

    private func observeStatus() {
        if let observer {
            NotificationCenter.default.removeObserver(observer)
        }
        guard let connection = manager?.connection else { return }
        observer = NotificationCenter.default.addObserver(
            forName: .NEVPNStatusDidChange, object: connection, queue: .main
        ) { [weak self] _ in
            Task { @MainActor in self?.syncVPNStatus() }
        }
    }

    private func syncVPNStatus() {
        vpnStatus = manager?.connection.status ?? .invalid
        refreshSharedStatus()
    }

    // MARK: - 扩展进程状态轮询

    private func startPolling() {
        statusTimer = Timer.scheduledTimer(withTimeInterval: 2, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refreshSharedStatus() }
        }
    }

    private func refreshSharedStatus() {
        let defaults = SharedConfig.defaults
        phase = defaults.string(forKey: SharedConfig.Key.phase) ?? ""
        let sharedError = defaults.string(forKey: SharedConfig.Key.error) ?? ""
        // 只在连接中/连接失败时采纳扩展错误，避免旧错误常驻界面；
        // 扩展被系统杀掉（内存超限）时 phase 会停在旧值，
        // 以 NEVPNStatus 为准，不假绿。
        if !sharedError.isEmpty && (isOn || vpnStatus == .disconnected) {
            lastError = sharedError
        }
    }

    // MARK: - 后台执行 Go 阻塞调用（导入抓取/生成）

    private func runBusy(_ work: @escaping () -> [String: Any],
                         done: @escaping ([String: Any]) -> Void) {
        guard !busy else { return }
        busy = true
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let result = work()
            DispatchQueue.main.async {
                self?.busy = false
                done(result)
            }
        }
    }
}
