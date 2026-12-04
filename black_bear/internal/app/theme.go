package app

// 本文件定义 black_bear 的黑白主题：墨 · 纸。
//
// 做法是在 Lobe UI 的 Token 上做两件事，而不是在业务代码里自绘色板：
//
//  1. 去饱和：把所有彩色 Token 按亮度折成灰阶。Lobe 的底色、文本、描边本来
//     就是中性灰，受影响的主要是 Info / Success / Warning / Error 与调色板；
//     折成灰阶后，状态之间只剩明度差 —— 这正是黑白设计里该有的层级手段。
//  2. 覆写：用一套印刷感的墨（#111）/ 纸（#FFF、#FAFAFA）数值盖掉背景、
//     文本、描边、主色与选中色，让界面从"灰蓝的中后台"变成"黑白纸面"。
//
// 这样按钮、Tag、Alert、列表选中、输入框仍按 Token 取色（SPEC 第 6 节的要求
// 不变），只是 Token 换成了黑白色。

import (
	"math"
	"reflect"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var (
	uiColorType = reflect.TypeOf(ui.Color{})

	// appTheme 在包初始化时建一次：theme.Config 会被记住，逐帧新建会泄漏。
	appTheme = theme.NewConfig(monoLight(), monoDark())
)

// monoLight / monoDark 返回黑白色的 Lobe Token 集合。
func monoLight() theme.Tokens {
	t := *theme.Light()
	applyMono(&t, false)
	return t
}

func monoDark() theme.Tokens {
	t := *theme.Dark()
	applyMono(&t, true)
	return t
}

// applyMono 先整体去饱和，再按明暗写人眼可读的墨/纸值。
func applyMono(t *theme.Tokens, dark bool) {
	desaturate(t)

	g := func(v uint8) ui.Color { return ui.RGB(v, v, v) }

	if dark {
		t.BgLayout = g(0x00)
		t.BgBase = g(0x00)
		t.BgContainer = g(0x0D)
		t.BgContainerSecondary = g(0x17)
		t.BgContainerDisabled = g(0x14)
		t.BgElevated = g(0x14)
		t.Border = g(0x28)
		t.BorderSecondary = g(0x1F)
		t.BorderDisabled = g(0x1F)
		t.Split = ui.RGBA(255, 255, 255, 0.07)

		t.Text = g(0xED)
		t.TextHeading = g(0xFF)
		t.TextBase = g(0xED)
		t.TextLabel = g(0xB8)
		t.TextSecondary = g(0xB8)
		t.TextDescription = g(0x9E)
		t.TextTertiary = g(0x8F)
		t.TextQuaternary = g(0x6B)
		t.TextPlaceholder = g(0x6B)
		t.TextDisabled = g(0x55)
		t.TextLightSolid = g(0xFF)
		t.Icon = g(0x8F)
		t.IconHover = g(0xC0)

		t.Link = g(0xF2)
		t.LinkHover = g(0xFF)
		t.LinkActive = g(0xD9)

		t.Primary = g(0xF2)
		t.PrimaryHover = g(0xFF)
		t.PrimaryActive = g(0xD9)
		t.PrimaryForeground = g(0x0A)
		t.PrimaryBg = g(0x17)
		t.PrimaryBgHover = g(0x1F)
		t.PrimaryBorder = g(0xF2)
		t.PrimaryBorderHover = g(0xFF)
		t.PrimaryText = g(0xF2)
		t.PrimaryTextHover = g(0xFF)
		t.PrimaryTextActive = g(0xD9)

		t.Yellow9 = g(0x2E) // 文本选中底色

		t.Error = g(0xFA)
		t.ErrorHover = g(0xFF)
		t.ErrorActive = g(0xD4)
		t.ErrorText = g(0xFA)
		t.ErrorTextHover = g(0xFF)
		t.ErrorTextActive = g(0xD4)
		t.ErrorBorder = g(0xFA)
		t.ErrorBorderHover = g(0xFF)

		t.Warning = g(0xA6)
		t.WarningHover = g(0xB8)
		t.WarningActive = g(0x8A)
		t.WarningText = g(0xA6)
		t.WarningTextHover = g(0xB8)
		t.WarningTextActive = g(0x8A)
		t.WarningBorder = g(0xA6)
		t.WarningBorderHover = g(0xB8)

		t.Success = g(0xD9)
		t.SuccessHover = g(0xED)
		t.SuccessActive = g(0xBF)
		t.SuccessText = g(0xD9)
		t.SuccessTextHover = g(0xED)
		t.SuccessTextActive = g(0xBF)
		t.SuccessBorder = g(0xD9)
		t.SuccessBorderHover = g(0xED)

		t.Info = g(0x8F)
		t.InfoHover = g(0xA0)
		t.InfoActive = g(0x75)
		t.InfoText = g(0x8F)
		t.InfoTextHover = g(0xA0)
		t.InfoTextActive = g(0x75)
		t.InfoBorder = g(0x8F)
		t.InfoBorderHover = g(0xA0)

		return
	}

	// 浅色：白纸 + 墨字。页面底(#FAFAFA)与卡片白(#FFF)用 10 级差分开，
	// 分隔全部交给 1px 发丝线，不投重阴影。
	t.BgLayout = g(0xFA)
	t.BgBase = g(0xFF)
	t.BgContainer = g(0xFF)
	t.BgContainerSecondary = g(0xF7)
	t.BgContainerDisabled = g(0xFA)
	t.BgElevated = g(0xFF)
	t.Border = g(0xE2)
	t.BorderSecondary = g(0xF0)
	t.BorderDisabled = g(0xF0)
	t.Split = ui.RGBA(0, 0, 0, 0.06)

	t.Text = g(0x11)
	t.TextHeading = g(0x00)
	t.TextBase = g(0x11)
	t.TextLabel = g(0x4D)
	t.TextSecondary = g(0x52)
	t.TextDescription = g(0x6E)
	t.TextTertiary = g(0x7A)
	t.TextQuaternary = g(0xA6)
	t.TextPlaceholder = g(0xA6)
	t.TextDisabled = g(0xBF)
	t.TextLightSolid = g(0xFF)
	t.Icon = g(0x7A)
	t.IconHover = g(0x33)

	t.Link = g(0x11)
	t.LinkHover = g(0x00)
	t.LinkActive = g(0x2E)

	t.Primary = g(0x11)
	t.PrimaryHover = g(0x00)
	t.PrimaryActive = g(0x2E)
	t.PrimaryForeground = g(0xFF)
	t.PrimaryBg = g(0xF5)
	t.PrimaryBgHover = g(0xEC)
	t.PrimaryBorder = g(0x11)
	t.PrimaryBorderHover = g(0x00)
	t.PrimaryText = g(0x11)
	t.PrimaryTextHover = g(0x00)
	t.PrimaryTextActive = g(0x2E)

	t.Yellow9 = g(0xE8) // 文本选中底色

	// 状态色只剩明度：error 最深、success 次之、warning 与 info 更浅。
	t.Error = g(0x1A)
	t.ErrorHover = g(0x2E)
	t.ErrorActive = g(0x00)
	t.ErrorText = g(0x1A)
	t.ErrorTextHover = g(0x2E)
	t.ErrorTextActive = g(0x00)
	t.ErrorBorder = g(0x1A)
	t.ErrorBorderHover = g(0x00)

	t.Warning = g(0x6B)
	t.WarningHover = g(0x7A)
	t.WarningActive = g(0x4D)
	t.WarningText = g(0x6B)
	t.WarningTextHover = g(0x7A)
	t.WarningTextActive = g(0x4D)
	t.WarningBorder = g(0x6B)
	t.WarningBorderHover = g(0x7A)

	t.Success = g(0x3D)
	t.SuccessHover = g(0x4A)
	t.SuccessActive = g(0x22)
	t.SuccessText = g(0x3D)
	t.SuccessTextHover = g(0x4A)
	t.SuccessTextActive = g(0x22)
	t.SuccessBorder = g(0x3D)
	t.SuccessBorderHover = g(0x4A)

	t.Info = g(0x7A)
	t.InfoHover = g(0x8A)
	t.InfoActive = g(0x5C)
	t.InfoText = g(0x7A)
	t.InfoTextHover = g(0x8A)
	t.InfoTextActive = g(0x5C)
	t.InfoBorder = g(0x7A)
	t.InfoBorderHover = g(0x8A)
}

// desaturate 把所有 ui.Color 字段按亮度折成灰阶，保留各自的 alpha。
// 调色板与状态色都会落到中性灰，但彼此明度关系不变。
func desaturate(t *theme.Tokens) {
	v := reflect.ValueOf(t).Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Type() != uiColorType || !f.CanSet() {
			continue
		}
		c := f.Interface().(ui.Color)
		if c.R == c.G && c.G == c.B {
			continue
		}
		// Rec.709 亮度，比简单平均更接近人眼感受。
		lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
		g := uint8(math.Round(lum))
		f.Set(reflect.ValueOf(ui.Color{R: g, G: g, B: g, A: c.A}))
	}
}
