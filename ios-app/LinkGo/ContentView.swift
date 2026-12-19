import SwiftUI

// 四标签：首页 / 配置 / 数据 / 设置。白底黑字、自有样子，
// 列表式结构只取通用形态，不照搬任何现有客户端的布局细节。
struct ContentView: View {
    var body: some View {
        TabView {
            HomeView()
                .tabItem { Label("首页", systemImage: "house") }
            ProfileView()
                .tabItem { Label("配置", systemImage: "list.bullet.rectangle") }
            DataView()
                .tabItem { Label("数据", systemImage: "chart.bar") }
            SettingsView()
                .tabItem { Label("设置", systemImage: "gearshape") }
        }
        .tint(.black)
    }
}

// MARK: - 首页：连接开关、模式、当前节点

struct HomeView: View {
    @EnvironmentObject private var manager: TunnelManager

    var body: some View {
        NavigationStack {
            List {
                Section {
                    VStack(spacing: 12) {
                        Text(manager.statusText)
                            .font(.title2).bold()
                        if !manager.phase.isEmpty && manager.isOn {
                            Text(manager.phase)
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                        Button {
                            if manager.isOn { manager.stop() } else { manager.start() }
                        } label: {
                            Text(manager.isOn ? "断开" : "连接")
                                .font(.headline)
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 10)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.black)
                        .disabled(manager.busy || (!manager.hasProfile && !manager.isOn))
                        // libbox Stub 明示：接入真实内核后删此行。
                        Text("骨架阶段：内核（libbox）还没接上，连接会如实报错，不会假装连通。")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .listRowSeparator(.hidden)
                }

                if !manager.hasProfile {
                    // 空状态文案与桌面版一致（ui/panel.html）。
                    Section {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("还没有节点？").bold()
                            Text("本软件不内置任何节点。请导入你自己的订阅链接或节点，导入后就能在这里连接。")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                            Text("当前节点：尚未选择，先到「配置」导入你自己的节点")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    }
                } else {
                    Section("当前配置") {
                        LabeledContent("配置", value: manager.profileName.isEmpty ? "未命名" : manager.profileName)
                        LabeledContent("节点", value: "\(manager.nodeCount) 个")
                        LabeledContent("选中", value: manager.selectedNode.isEmpty ? "自动选择" : manager.selectedNode)
                        if manager.skippedCount > 0 {
                            LabeledContent("导入跳过", value: "\(manager.skippedCount) 条无法识别")
                        }
                    }
                }

                Section("分流模式") {
                    Picker("分流模式", selection: Binding(
                        get: { manager.mode },
                        set: { manager.setMode($0) }
                    )) {
                        Text("规则").tag("rule")
                        Text("全局").tag("global")
                        Text("直连").tag("direct")
                    }
                    .pickerStyle(.segmented)
                    Text("规则：国内与局域网直连，其余走节点；全局：除局域网外全走节点；直连：全部不走节点。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }

                if !manager.importMessage.isEmpty {
                    Section {
                        Text(manager.importMessage).font(.footnote)
                    }
                }
                if !manager.lastError.isEmpty {
                    Section {
                        Text(manager.lastError)
                            .font(.footnote)
                            .foregroundStyle(.red)
                    }
                }
            }
            .navigationTitle("链行")
        }
    }
}

// MARK: - 数据：计数与状态（流量统计待内核接入）

struct DataView: View {
    @EnvironmentObject private var manager: TunnelManager

    var body: some View {
        NavigationStack {
            List {
                Section("连接") {
                    LabeledContent("状态", value: manager.statusText)
                    if !manager.phase.isEmpty {
                        LabeledContent("阶段", value: manager.phase)
                    }
                    LabeledContent("模式", value: modeText(manager.mode))
                    LabeledContent("选中节点", value: manager.selectedNode.isEmpty ? "自动选择" : manager.selectedNode)
                }
                Section("配置") {
                    LabeledContent("已导入节点", value: "\(manager.nodeCount)")
                    LabeledContent("导入跳过", value: "\(manager.skippedCount)")
                    LabeledContent("可连接节点", value: "\(manager.generatedNodeCount)")
                    LabeledContent("内核不支持跳过", value: "\(manager.generateSkippedCount)")
                }
                Section("统计") {
                    LabeledContent("速度与流量统计", value: "待接入")
                    Text("流量与连接统计要等内核（libbox）接入后经其命令接口读取，待接入，这里不放假数字。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            .navigationTitle("数据")
            .onAppear { manager.refresh() }
        }
    }

    private func modeText(_ mode: String) -> String {
        switch mode {
        case "global": return "全局"
        case "direct": return "直连"
        default: return "规则"
        }
    }
}

// MARK: - 设置：关于、基础设施默认值明示、清除配置

struct SettingsView: View {
    @EnvironmentObject private var manager: TunnelManager
    @State private var confirmClear = false

    var body: some View {
        NavigationStack {
            List {
                Section("关于") {
                    LabeledContent("版本", value: "0.1.0（骨架）")
                    LabeledContent("桥接", value: GoBridge.version())
                    Text("链行是代理客户端工具，不内置任何节点、订阅或免费节点源；节点全部由你自己导入。无账号、无后台，订阅与节点只保存在本机。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                Section("基础设施默认值（非代理出口）") {
                    LabeledContent("直连 DNS", value: "223.5.5.5（DoH）")
                    LabeledContent("远程 DNS", value: "1.1.1.1（DoH，经节点）")
                    LabeledContent("规则集", value: "geosite-cn / geoip-cn")
                    LabeledContent("测速地址", value: "gstatic generate_204")
                    Text("以上只是 DNS、规则集与测速的基础设施地址，不是代理出口；正式版可在设置里更换或关闭。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                Section("配置管理") {
                    // 与桌面版一致的待接入占位：按钮禁用明示，不放假功能。
                    Button("导出配置（待接入）") {}
                        .disabled(true)
                    Button("导入配置（待接入）") {}
                        .disabled(true)
                    Button("代理共享（待接入）") {}
                        .disabled(true)
                    Button("删除已导入配置", role: .destructive) {
                        confirmClear = true
                    }
                    .disabled(!manager.hasProfile)
                }
                Section {
                    Text("当前为未签名骨架：内核（libbox）尚未接入、连接会如实报错「内核还没接上」，不能装机验证，等付费开发者账号开通后签名。图标为占位图；深色模式与扫码导入待接入。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            .navigationTitle("设置")
            .confirmationDialog("删除已导入的节点配置？", isPresented: $confirmClear) {
                Button("删除", role: .destructive) { manager.clearProfile() }
                Button("取消", role: .cancel) {}
            }
        }
    }
}
