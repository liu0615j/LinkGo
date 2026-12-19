//go:build !linkgo_embed_engine

package main

import "linkgo/internal/appcore"

// embeddedEngineFiles 在普通构建（开发/测试）里为空，引擎按旧顺序查找
// （--singbox / LINKGO_SINGBOX_PATH / 数据目录 / 程序旁 / PATH）。
// Windows 单文件试用版由 packaging/build-windows.sh 以
// -tags linkgo_embed_engine 构建，引擎内嵌在程序里，见
// engine_payload_embed.go。
func embeddedEngineFiles() []appcore.EmbeddedFile { return nil }
