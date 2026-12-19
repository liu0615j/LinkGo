import Foundation
import Linkbridge

// Go 桥接（gomobile XCFramework，包名 linkbridge）的 Swift 封装。
// 所有 Linkbridge* 调用集中在这里，命名按 gomobile 规则推导
// （包名首字母大写 + 函数名）；家链 Iosbridge 已在 macOS CI
// 实测过同一规则。骨架阶段未编译，首次 macOS 构建时须核对
// 生成的头文件，如有出入只改本文件。
// 约定与 Go 侧一致：返回 String 时空串 = 成功、非空 = 中文错误；
// 结构化结果返回 JSON 字符串，这里解析成字典。
enum GoBridge {
    static func version() -> String { LinkbridgeVersion() }

    @discardableResult
    static func configure(dataDir: String) -> String {
        LinkbridgeConfigure(dataDir)
    }

    /// PacketTunnel 扩展用：只读共享目录，并设 Go 内存上限。
    @discardableResult
    static func configureExtension(dataDir: String) -> String {
        LinkbridgeConfigureExtension(dataDir)
    }

    /// 导入客户粘贴的内容（订阅内容/分享链接/Clash YAML 自动识别）。
    /// 返回 {ok,error,profileName,source,nodeCount,skippedCount,warnings}。
    static func importContent(name: String, content: String) -> [String: Any] {
        parseJSON(LinkbridgeImportContent(name, content))
    }

    /// 抓取客户自己填写的订阅链接。阻塞调用（网络），放后台队列。
    static func importSubscription(url: String) -> [String: Any] {
        parseJSON(LinkbridgeImportSubscription(url))
    }

    static func clearProfile() -> String { LinkbridgeClearProfile() }

    /// 删除一条订阅/手动导入（id 来自 status 的 sources）。
    static func deleteSource(id: String) -> String { LinkbridgeDeleteSource(id) }

    /// 重新抓取一条订阅刷新（长按菜单「更新」）。阻塞调用，放后台队列。
    static func updateSource(id: String) -> [String: Any] {
        parseJSON(LinkbridgeUpdateSource(id))
    }

    /// {configured,readOnly,hasProfile,profileName,source,nodeCount,
    ///  skippedCount,mode,selectedNode,hasSingBoxConfig,generatorReady,
    ///  generatedNodeCount,generateSkippedCount,lastError}
    static func status() -> [String: Any] {
        parseJSON(LinkbridgeStatusJSON())
    }

    /// {ok,nodes:[{name,protocol,server,port}]}，不含凭据。
    static func listNodes() -> [String: Any] {
        parseJSON(LinkbridgeListNodesJSON())
    }

    static func setMode(_ mode: String) -> String { LinkbridgeSetMode(mode) }

    static func selectNode(_ name: String) -> String { LinkbridgeSelectNode(name) }

    /// 生成 sing-box JSON（singboxgen 直连 + iOS TUN 入站适配）
    /// 并写入共享目录。返回 {ok,configJSON,error,generatedCount,
    /// skipped:[{name,protocol,category,reason}],warnings}；
    /// skipped 是内核不支持被跳过的节点，界面须明示。
    static func generateSingBox() -> [String: Any] {
        parseJSON(LinkbridgeGenerateSingBoxJSON())
    }

    /// 扩展读已生成的 sing-box JSON。返回 {ok,configJSON,error}。
    static func readSingBoxConfig() -> [String: Any] {
        parseJSON(LinkbridgeReadSingBoxConfigJSON())
    }

    private static func parseJSON(_ text: String) -> [String: Any] {
        guard let data = text.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data),
              let dict = obj as? [String: Any] else {
            return [:]
        }
        return dict
    }
}
