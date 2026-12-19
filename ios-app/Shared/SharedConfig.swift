import Foundation

// 主 App 与 PacketTunnel 扩展共享的配置：App Group 容器、
// 数据目录、跨进程状态（扩展写、主 App 读）。
// 标识均为工作名阶段定值，改名时三处同步：project.yml 的
// Bundle ID、两个 .entitlements 的 App Group、这里的常量。
enum SharedConfig {
    static let appGroupID = "group.com.liu0615j.linkgo"
    static let appBundleID = "com.liu0615j.linkgo"
    static let tunnelBundleID = "com.liu0615j.linkgo.tunnel"

    /// App Group 共享容器下的 Go 数据目录（linkgo/）。
    /// 导入的 Profile（profile.json）与生成的 sing-box 配置
    /// （singbox.json）都在这里：主 App 写、扩展只读。
    static func dataDirPath() -> String {
        let fm = FileManager.default
        if let container = fm.containerURL(forSecurityApplicationGroupIdentifier: appGroupID) {
            return container.appendingPathComponent("linkgo", isDirectory: true).path
        }
        // 拿不到 App Group（签名未配好时）退回本进程沙盒，界面不崩、
        // 导入在本进程可用，但扩展读不到、连接不可用。
        // 正式签名后 entitlements 里有 App Group，不会走这里。
        let docs = fm.urls(for: .documentDirectory, in: .userDomainMask).first
        return (docs ?? fm.temporaryDirectory)
            .appendingPathComponent("linkgo", isDirectory: true).path
    }

    static var defaults: UserDefaults {
        UserDefaults(suiteName: appGroupID) ?? .standard
    }

    // 跨进程状态键：扩展写阶段/错误，主 App 定时读来显示。
    // 扩展被系统杀掉（内存超限等）时这些值会停在旧状态，
    // 主 App 须结合 NEVPNStatus 判断，不假绿。
    enum Key {
        static let phase = "lg_phase"
        static let error = "lg_error"
        static let mode = "lg_mode"
    }

    static func writeStatus(phase: String, error: String) {
        defaults.set(phase, forKey: Key.phase)
        defaults.set(error, forKey: Key.error)
    }
}
