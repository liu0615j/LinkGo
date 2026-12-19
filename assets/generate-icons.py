#!/usr/bin/env python3
"""从正式图标源图派生三端图标资产。

源图：assets/icon-source.webp（tai 2026-12-19 选定：白底、蓝色线条
小火箭、橙色火焰；原图火箭只占画面中部一小块）。本脚本裁掉四周
白边、把火箭放大到画布高度约 78% 并居中，贴回纯白底，生成：

- assets/app-icon-1024.png          正式图标资产（1024x1024，RGB 无透明）
- ios-app/.../AppIcon-1024.png      iOS AppIcon（与上图一致）
- android-spike/app/res/mipmap-*/ic_launcher.png  安卓各密度
  （48/72/96/144/192，AndroidManifest 以 @mipmap/ic_launcher 引用）
- cmd/linkgo/LinkGo.ico             Windows 多尺寸 ico
  （16/24/32/48/64/128/256）

Windows exe 图标另需把 ico 编进资源：cmd/linkgo/versioninfo.json +
goversioninfo 生成 cmd/linkgo/resource_windows_amd64.syso（Go 链接器
在 windows/amd64 构建时自动链接同目录 .syso，打包脚本无需改）。
换图标后重跑本脚本，再重跑：
  go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.4.0 \
    -64 -o cmd/linkgo/resource_windows_amd64.syso cmd/linkgo/versioninfo.json
（在仓库根目录执行；versioninfo.json 里的 IconPath 相对仓库根。
注意 versioninfo.json 里的版本号须与 internal/appcore.AppVersion
保持一致，升版时一并改并重跑上面命令。）

用法：python3 assets/generate-icons.py
依赖：Pillow（PIL）。
"""
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parent.parent
SOURCE = ROOT / "assets" / "icon-source.webp"
SIZE = 1024
# 火箭（蓝线+橙火焰）占画布高度比例：太小在桌面/主屏看不清，
# 太大安卓圆形遮罩会贴边；78% 上下各留约 11% 白边。
ROCKET_HEIGHT_RATIO = 0.78
# 非白像素阈值：源图白底有轻微压缩噪点，min 通道 < 242 视为火箭。
NON_WHITE = 242
CROP_PAD = 8  # 裁剪框外扩像素，避免切掉抗锯齿边缘

ANDROID_MIPMAPS = {
    "mipmap-mdpi": 48,
    "mipmap-hdpi": 72,
    "mipmap-xhdpi": 96,
    "mipmap-xxhdpi": 144,
    "mipmap-xxxhdpi": 192,
}
ICO_SIZES = [16, 24, 32, 48, 64, 128, 256]


def build_master() -> Image.Image:
    src = Image.open(SOURCE).convert("RGB")
    # 找非白像素包围盒（不用 numpy，逐行扫 alpha 化的差值图）。
    gray = src.convert("L")
    mask = gray.point(lambda v: 255 if v < NON_WHITE else 0)
    bbox = mask.getbbox()
    if bbox is None:
        raise SystemExit(f"源图全白，找不到火箭：{SOURCE}")
    left = max(0, bbox[0] - CROP_PAD)
    upper = max(0, bbox[1] - CROP_PAD)
    right = min(src.width, bbox[2] + CROP_PAD)
    lower = min(src.height, bbox[3] + CROP_PAD)
    rocket = src.crop((left, upper, right, lower))

    target_h = round(SIZE * ROCKET_HEIGHT_RATIO)
    target_w = round(rocket.width * target_h / rocket.height)
    if target_w > SIZE:  # 宽图兜底：按宽缩放
        target_w = SIZE
        target_h = round(rocket.height * target_w / rocket.width)
    rocket = rocket.resize((target_w, target_h), Image.LANCZOS)

    canvas = Image.new("RGB", (SIZE, SIZE), (255, 255, 255))
    canvas.paste(rocket, ((SIZE - target_w) // 2, (SIZE - target_h) // 2))
    return canvas


def save(img: Image.Image, path: Path, **kw) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    img.save(path, **kw)
    print(f"{path.relative_to(ROOT)}  {img.size[0]}x{img.size[1]}")


def main() -> None:
    master = build_master()
    save(master, ROOT / "assets" / "app-icon-1024.png")
    save(master, ROOT / "ios-app" / "LinkGo" / "Assets.xcassets"
         / "AppIcon.appiconset" / "AppIcon-1024.png")
    for folder, px in ANDROID_MIPMAPS.items():
        save(master.resize((px, px), Image.LANCZOS),
             ROOT / "android-spike" / "app" / "res" / folder / "ic_launcher.png")
    ico = ROOT / "cmd" / "linkgo" / "LinkGo.ico"
    ico.parent.mkdir(parents=True, exist_ok=True)
    master.save(ico, format="ICO", sizes=[(s, s) for s in ICO_SIZES])
    print(f"{ico.relative_to(ROOT)}  sizes={ICO_SIZES}")


if __name__ == "__main__":
    main()
