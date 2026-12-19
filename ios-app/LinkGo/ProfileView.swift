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

                Section(manager.hasProfile
                        ? "节点（\(manager.nodeCount) 个，点选切换）"
                        : "节点") {
                    if !manager.hasProfile {
                        // 空状态文案与桌面版一致（ui/panel.html）。
                        VStack(alignment: .leading, spacing: 6) {
                            Text("还没有节点，导入你自己的订阅或节点").bold()
                            Text("本软件不内置任何节点。")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    } else {
                        nodeRow(name: "", title: "自动选择", detail: "按延迟自动选最快")
                        ForEach(manager.nodes) { node in
                            nodeRow(name: node.name,
                                    title: node.name,
                                    detail: "\(node.protocol) · \(node.server):\(node.port)")
                        }
                        // 单节点/全部测速要等内核命令接口，禁用明示。
                        Button("全部测速（待接入）") {}
                            .disabled(true)
                    }
                }
            }
            .navigationTitle("配置")
            .fileImporter(isPresented: $showFileImporter,
                          allowedContentTypes: [.text, .data]) { result in
                importFile(result)
            }
        }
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
