package linkgocore

// SagerNet gomobile fork 要求被 bind 的模块声明其依赖
// （sing-box 的 cmd/internal/build_libbox 同样 blank import）。
import _ "github.com/sagernet/gomobile"
