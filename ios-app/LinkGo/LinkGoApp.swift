import SwiftUI

// 链行 LinkGo（工作名）iOS 主 App 入口。
// 白底黑字、自有界面（不照搬任何现有客户端）；深色模式二期再做，
// 骨架阶段固定浅色。软件不内置任何节点，客户自己导入订阅/节点。
// 状态：未签名、不能装机、未真机验证（无付费开发者账号）。
@main
struct LinkGoApp: App {
    @StateObject private var manager = TunnelManager()

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(manager)
                .preferredColorScheme(.light)
        }
    }
}
