# black_bear — Logo Guidelines（简版）

## 1. 标志

- **想法**：熊耳墨块里的一个小写 b——首字母是 b，方形是“窝”，镂空是钥匙孔。
- **版本**：横向 lockup · 竖向 lockup · 纯符号 · 应用图标（黑底白 b）。
- **文件**：
  - 主符号：`blackbear-symbol.svg`（单色、镂空）
  - 横向/竖向：`blackbear-lockup-horizontal.svg`、`blackbear-lockup-stacked.svg`
  - 应用图标：`blackbear-appicon.svg` + `variants/appicon/`
  - 网页：`variants/web/`
  - 词标：Manrope SemiBold 转曲（OFL 许可），见 `wordmark.svg`；**不要用字体重新打字**。

## 2. 留白

留白 = **符号宽度的 1/4**（约 40 px @ 160 px 符号）。横向 lockup 以符号高度为基准，四周至少留 0.5× 符号高度；留白随标志等比缩放，不要写死毫米数。

## 3. 最小尺寸

| 版本 | 屏幕 | 印刷 |
|---|---|---|
| 横向 lockup | 宽 160 px | 宽 40 mm |
| 纯符号 | 16 px（用 favicon / app icon 文件） | 6 mm |
| 应用图标 | 16 px | — |

## 4. 颜色

| 名称 | HEX | RGB | CMYK（近似，打样确认） |
|---|---|---|---|
| Ink 墨 | `#111111` | 17, 17, 17 | 0, 0, 0, 93 |
| Paper 纸 | `#F7F7F5` | 247, 247, 245 | 0, 0, 1, 3 |

**批准组合**：
- 白/纸底：黑色单色符号或横向 lockup。
- 黑/深色底：反白符号或反白 lockup（`*-white.svg`）。
- 应用图标：黑底 + 纸色 b（`blackbear-appicon.svg`）。
- 单色印刷：只用 Ink，b 为纸色镂空。

不要引入第三个品牌色；黑熊的产品界面本身就是黑白灰。

## 5. 字体

- 词标：Manrope SemiBold（SIL Open Font License 1.1），已转曲。
- 界面：沿用系统无衬线字体（Segoe UI / 系统栈），不要把词标的字距套到界面标题上。
- 网页回退：`Segoe UI, Inter, system-ui, sans-serif`。

## 6. 不要

- 不要拉伸、压扁、旋转标志。
- 不要给 b 换色、加描边、加阴影、加渐变。
- 不要拆开或重排耳朵、b 与镂空 counter。
- 不要在复杂照片上直接放标志；先加深色/纸色容器。
- 不要用字体重新输入 `black_bear` 当词标。
- 不要把应用图标里的白色 b 改成灰色或半透明。

## 7. 文件与问题

主文件：`E:\codes\go_projects\mcp_projects\black_bear\design\logo\`
维护：black_bear 项目。
