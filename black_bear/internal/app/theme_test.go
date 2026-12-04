package app

import (
	"math"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestMonochromeTokens 守住"黑白"这个视觉约定:两套主题的每个颜色 Token
// 都必须是灰阶(R=G=B),否则界面里会混进彩色。
func TestMonochromeTokens(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tk := appTheme.Tokens(dark)
		v := reflect.ValueOf(tk).Elem()
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if f.Type() != uiColorType {
				continue
			}
			c := f.Interface().(ui.Color)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("dark=%v: Token %s = %+v 不是灰阶", dark, v.Type().Field(i).Name, c)
			}
		}
	}
}

// TestInkAndPaperContrast 守住可读性:正文与次要文字的对比度要达到 WCAG AA
// (正文 7:1 是更严的 AAA,黑白设计里做得到)。
func TestInkAndPaperContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tk := appTheme.Tokens(dark)
		body := contrastRatio(tk.Text, tk.BgLayout)
		desc := contrastRatio(tk.TextDescription, tk.BgLayout)
		if body < 7 {
			t.Fatalf("dark=%v: 正文对比度 %.1f:1 低于 7:1", dark, body)
		}
		if desc < 4.5 {
			t.Fatalf("dark=%v: 次要文字对比度 %.1f:1 低于 4.5:1", dark, desc)
		}
	}

	light := appTheme.Tokens(false)
	if !(light.Primary.R < 0x20 && light.PrimaryForeground.R > 0xF0) {
		t.Fatalf("浅色主题的主色应是墨底纸字,实际 %+v / %+v", light.Primary, light.PrimaryForeground)
	}
}

// contrastRatio 是 WCAG 2.x 的对比度公式,两色先叠到不透明底色上。
func contrastRatio(fg, bg ui.Color) float64 {
	l1, l2 := luminance(fg, bg), luminance(bg, bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func luminance(c, bg ui.Color) float64 {
	// 半透明色先与背景合成,避免 Token 里的 alpha 让比值失真。
	a := float64(c.A) / 255
	mix := func(x, y uint8) float64 {
		v := float64(x)*a + float64(y)*(1-a)
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*mix(c.R, bg.R) + 0.7152*mix(c.G, bg.G) + 0.0722*mix(c.B, bg.B)
}
