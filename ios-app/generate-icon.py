#!/usr/bin/env python3
"""iOS 图标已定稿（tai 2026-12-19 选定白底蓝线小火箭+橙色火焰）。

正式源图与派生脚本在仓库根 assets/（icon-source.webp +
generate-icons.py，一并生成安卓 mipmap、Windows ico 与本目录的
AppIcon-1024.png）。本脚本只保留旧入口：转调 assets/generate-icons.py，
避免再生成旧的双链环占位图覆盖定稿图标。

用法：python3 ios-app/generate-icon.py
"""
import runpy
from pathlib import Path

if __name__ == "__main__":
    script = Path(__file__).resolve().parent.parent / "assets" / "generate-icons.py"
    runpy.run_path(str(script), run_name="__main__")
