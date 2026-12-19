//go:build linkgo_embed_engine

package main

import (
	_ "embed"

	"linkgo/internal/appcore"
)

// 单文件版内嵌的官方 sing-box 1.14.9 Windows 二进制（gzip 压缩存放，
// 第一次打开释放到数据目录并校验哈希）。assets/ 由
// packaging/build-windows.sh 在构建时生成（下载官方包、校验官方 zip
// SHA256 后压缩），构建完即删除，不进源码。哈希为解压后内容：
// sing-box.exe 与 libcronet.dll 均为官方包原样文件，2026-12-18 实测。

//go:embed assets/sing-box.exe.gz
var embeddedSingBoxGz []byte

//go:embed assets/libcronet.dll.gz
var embeddedLibcronetGz []byte

//go:embed assets/LICENSE-sing-box.txt
var embeddedSingBoxLicense []byte

//go:embed assets/THIRD_PARTY_NOTICES.md
var embeddedNotices []byte

func embeddedEngineFiles() []appcore.EmbeddedFile {
	return []appcore.EmbeddedFile{
		{
			Name:       "sing-box.exe",
			Data:       embeddedSingBoxGz,
			Gzipped:    true,
			SHA256:     "3b05bed4dcbfcaf2cea3de786486d8bcc0354582b104a31db67c3a7c27ff9b2c",
			Executable: true,
		},
		{
			Name:    "libcronet.dll",
			Data:    embeddedLibcronetGz,
			Gzipped: true,
			SHA256:  "605af9efeb8daeab3926f6c3f34e0f075edf31645e2952be2e2a5dca13a97fc2",
		},
		{Name: "LICENSE-sing-box.txt", Data: embeddedSingBoxLicense},
		{Name: "THIRD_PARTY_NOTICES.md", Data: embeddedNotices},
	}
}
