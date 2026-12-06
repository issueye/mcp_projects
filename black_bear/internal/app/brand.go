package app

// 标题栏/侧栏的 b.ear 标志。两个 128px PNG 随二进制嵌入：
//   - light：墨块 + 镂空 b，贴在浅色标题栏上
//   - dark ：纸块 + 镂空 b，贴在深色标题栏上（b 洞透出标题栏底色）
// 这个标记代替原来的 "bb" 文字块；解码失败时由调用方回退。

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

//go:embed brandicon-light.png
var brandLightPNG []byte

//go:embed brandicon-dark.png
var brandDarkPNG []byte

var (
	brandOnce  sync.Once
	brandLight *ui.Bitmap
	brandDark  *ui.Bitmap
)

// brandBitmap 返回当前主题下应显示的标志；两个图都解码失败时返回 nil。
func brandBitmap(tk *theme.Tokens) *ui.Bitmap {
	brandOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(brandLightPNG); err == nil {
			brandLight = bmp
		}
		if bmp, err := ui.DecodeBitmap(brandDarkPNG); err == nil {
			brandDark = bmp
		}
	})
	if tk != nil && tk.Dark {
		if brandDark != nil {
			return brandDark
		}
	}
	return brandLight
}
