# black_bear — logo kit

方向 **C · b.ear**：熊耳墨块里的一个小写 `b`。首字母是 b，方形是“窝”，镂空的 b 同时读作钥匙孔。

## 文件

| 文件 | 用途 |
|---|---|
| `blackbear-symbol.svg` | **主符号**，单色、镂空 b；用于白/纸底、单色印刷 |
| `blackbear-appicon.svg` | **应用图标**：黑底 + 纸色 b（在任何桌面背景上都保留对比） |
| `blackbear-lockup-horizontal.svg` | 横向 lockup（符号 + 转曲词标） |
| `blackbear-lockup-stacked.svg` | 竖向 lockup |
| `variants/blackbear-black.svg` | 单色黑版（透明 b 洞） |
| `variants/blackbear-white.svg` | 反白版（白块 + 深色 b 洞），用于深底 |
| `variants/blackbear-square.svg` | 带留白的方形头像母版 |
| `variants/blackbear-favicon.svg` | 紧裁 favicon 母版 |
| `variants/blackbear-lockup-*-white.svg` | 反白 lockup |
| `variants/appicon/appicon-16…1024.png` | 应用图标 PNG 阶梯 |
| `variants/web/` | `favicon.ico`、favicon SVG/PNG、apple-touch-icon、icon-192/512、maskable、`site.webmanifest`、`head-snippet.html` |
| `guidelines.md` | 一页使用规范：留白、最小尺寸、颜色、禁用方式 |
| `presentation.html` + `slides/` | 5 页演示板（封面、brief、最终设计、mockups、对比/建议） |
| `concepts.png` | 第一轮三个概念的总览（C 为推荐方向） |
| `brief.md` | 假设、词图、概念与推荐 |
| `make_*.py` | 可复现的生成脚本；`fonts/` 内是 Manrope 与 OFL 许可 |

## 怎么用

- **浅色/纸底**：`blackbear-symbol.svg`、`blackbear-lockup-horizontal.svg`。
- **深色底**：`variants/blackbear-white.svg`、`variants/blackbear-lockup-horizontal-white.svg`。
- **应用图标**：`blackbear-appicon.svg`（或 `variants/appicon/appicon-*.png`）。
- **浏览器标签**：`variants/web/favicon.ico` / `favicon.svg`。
- 词标已转曲，**不要用字体重新输入** `black_bear`；词标字体为 Manrope SemiBold（SIL OFL 1.1）。

## 技术说明

- 主符号 `viewBox="0 0 256 256"`，单色 `#111111`，b 的镂空是真正的负空间（`fill-rule="evenodd"`），不是白色假洞。
- b 是自绘几何字母：竖干 `x=76..104`，碗 `centre (136,152) r=44`；counter 用同色圆 `r=21` 填回。
- 词标从 Manrope 600 转曲，64 px 时宽 342.7；横向 lockup 640×256，竖向 512×360。
- 16 px 已实测可读；`svg_audit.py` 99/100（唯一提示是画布上下留白的光学中心建议，非错误）。
- app icon 的 b 用纸色而不是镂空：避免黑块在深色任务栏里只剩白 b 时 b 消失。

## 边界

- 未做商标检索；正式商用前建议做专业检索。
- CMYK 值为近似，印刷前让印厂打样确认；没有 Pantone 指定。
- mockups 是演示板渲染的示意，不是真实应用截图。
- 目前只交付设计文件，**未改** `black_bear/assets/` 或应用内图标；需要接入时再改构建资源。
