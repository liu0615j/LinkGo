// Package merged 只是合并 bind 的模块锚点：一次 gomobile bind 同时绑定
// libbox 与自有核心，避免两个 AAR 的 go.Seq 等运行时类重复。
package merged

import (
	_ "github.com/sagernet/gomobile"
	_ "github.com/sagernet/sing-box/experimental/libbox"
	_ "linkgo/androidspike/core"
)
