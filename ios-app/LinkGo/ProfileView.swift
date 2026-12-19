import SwiftUI
import UniformTypeIdentifiers

// 配置页：导入（订阅链接 / 粘贴内容 / 文件）+ 节点列表选节点。
// 软件不内置节点，导入内容全部来自客户自己填写/粘贴/选择的文件。
// 扫码导入二期（相机权限文案已备在 Info.plist）。
struct ProfileView: View {
    @EnvironmentObject private var manager: TunnelManager
    @State private var subscriptionURL = ""
    @State private var pasteContent = ""
    @State private var showFileImporter = false
    @State private var pendingDelete: SourceItem?
    @State private var expanded: Set<String> = []

    var body: some View {
        NavigationStack {
            List {
                Section("导入订阅链接") {
                    TextField("https://…（你自己的订阅地址）", text: $subscriptionURL)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button("导入订阅") {
                        manager.importSubscription(url: subscriptionURL)
                    }
                    .disabled(manager.busy || subscriptionURL.isEmpty)
                    Text("只访问你填写的地址；订阅内容只保存在本机。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }

                Section("粘贴导入") {
                    TextEditor(text: $pasteContent)
                        .frame(minHeight: 90)
                        .font(.system(.footnote, design: .monospaced))
                    Button("导入粘贴内容") {
                        manager.importContent(name: "", content: pasteContent)
                    }
                    .disabled(manager.busy || pasteContent.isEmpty)
                    Text("支持 Clash YAML、base64 节点列表、多行或单个分享链接（ss/vmess/vless/trojan/hysteria2/tuic/anytls），自动识别；无法识别或不支持的条目会明示跳过计数。")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    Button("从文件导入…") { showFileImporter = true }
                        .disabled(manager.busy)
                    // 扫码二期：禁用按钮明示待接入（相机权限文案已备），
                    // 不放点了没反应的假入口。
                    Button("扫码导入（待接入）") {}
                        .disabled(true)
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

                if !manager.hasProfile {
                    Section("节点") {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("还没有节点，导入你自己的订阅或节点").bold()
                            Text("本软件不内置任何节点。")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    }
                } else {
                    // 订阅分组：默认收起，点行展开/收起节点；
                    // 长按订阅行弹菜单（更新/删除）。测延迟 iOS
                    // 还没接入，不放假按钮。
                    Section("我的订阅 / 节点（\(manager.nodeCount) 个）") {
                        nodeRow(name: "", title: "自动选择", detail: "按延迟自动选最快")
                        ForEach(manager.sources) { source in
                            DisclosureGroup(isExpanded: Binding(
                                get: { expanded.contains(source.id) },
                                set: { open in
                                    if open { expanded.insert(source.id) }
                                    else { expanded.remove(source.id) }
                                })) {
                                ForEach(manager.nodes.filter { $0.sourceId == source.id }) { node in
                                    nodeRow(name: node.name,
                                            title: node.name,
                                            detail: "\(node.protocol) · \(node.server):\(node.port)")
                                }
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(sourceTitle(source))
                                        Text(sourceMeta(source))
                                            .font(.footnote)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                    if source.kind == "subscription" {
                                        Button {
                                            manager.updateSource(source.id)
                                        } label: {
                                            Image(systemName: "arrow.clockwise.circle")
                                        }
                                        .buttonStyle(.borderless)
                                        .accessibilityLabel("更新订阅")
                                    }
                                }
                            }
                            .contextMenu {
                                if source.kind == "subscription" {
                                    Button("更新订阅") {
                                        manager.updateSource(source.id)
                                    }
                                }
                                Button("删除", role: .destructive) {
                                    pendingDelete = source
                                }
                            }
                        }
                        Text("点击订阅可以折叠和展开子节点；右边刷新图标更新订阅；长按订阅行可更新或删除。这里只显示订阅域名，不显示完整链接。")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .navigationTitle("配置")
            .confirmationDialog("删除这一条？",
                                isPresented: Binding(
                                    get: { pendingDelete != nil },
                                    set: { if !$0 { pendingDelete = nil } })) {
                Button("删除", role: .destructive) {
                    if let source = pendingDelete {
                        manager.deleteSource(source.id)
                    }
                    pendingDelete = nil
                }
                Button("取消", role: .cancel) { pendingDelete = nil }
            } message: {
                if let source = pendingDelete {
                    Text("确定删除「\(sourceTitle(source))」吗？它的 \(source.nodeCount) 个节点会一起删掉，其他订阅不受影响。")
                }
            }
            .fileImporter(isPresented: $showFileImporter,
                          allowedContentTypes: [.text, .data]) { result in
                importFile(result)
            }
        }
    }

    private func sourceTitle(_ source: SourceItem) -> String {
        let sameKind = manager.sources.filter { $0.kind == source.kind }
        let index = (sameKind.firstIndex(of: source) ?? 0) + 1
        if source.kind == "subscription" {
            return "订阅 \(index) · \(source.label)"
        }
        return source.label.isEmpty || source.label == "手动导入"
            ? "手动导入 \(index)"
            : "手动导入 \(index) · \(source.label)"
    }

    private func sourceMeta(_ source: SourceItem) -> String {
        var parts = ["\(source.nodeCount) 个节点"]
        if source.total > 0 {
            parts.append("已用 \(fmtBytes(source.upload + source.download)) / \(fmtBytes(source.total))")
        }
        if source.expire > 0 {
            let d = Date(timeIntervalSince1970: TimeInterval(source.expire))
            let f = DateFormatter()
            f.dateFormat = "yyyy-MM-dd"
            parts.append("到期 \(f.string(from: d))")
        }
        return parts.joined(separator: " · ")
    }

    private func fmtBytes(_ n: Int64) -> String {
        let units = ["B", "KB", "MB", "GB", "TB"]
        var v = Double(n)
        var i = 0
        while v >= 1024 && i < units.count - 1 { v /= 1024; i += 1 }
        return i == 0 ? "\(n)B" : String(format: v >= 100 ? "%.0f%@" : "%.1f%@", v, units[i])
    }

    private func nodeRow(name: String, title: String, detail: String) -> some View {
        Button {
            manager.selectNode(name)
        } label: {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(.primary)
                    Text(detail)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                if manager.selectedNode == name {
                    Image(systemName: "checkmark")
                        .foregroundStyle(.black)
                }
            }
        }
    }

    private func importFile(_ result: Result<URL, Error>) {
        switch result {
        case .failure(let error):
            manager.lastError = "打开文件失败：\(error.localizedDescription)"
        case .success(let url):
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            do {
                let content = try String(contentsOf: url, encoding: .utf8)
                manager.importContent(name: url.deletingPathExtension().lastPathComponent,
                                      content: content)
            } catch {
                manager.lastError = "读取文件失败：\(error.localizedDescription)"
            }
        }
    }
}
