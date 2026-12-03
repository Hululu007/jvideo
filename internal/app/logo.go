package app

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// logo.png is the app icon's rounded square alone, without the room Apple's
// grid leaves around it, drawn from resources/icon.svg at 128 pixels.
//
//go:embed logo.png
var logoPNG []byte

// logo is the Douyin mode icon, at the top left beside its name.
var logo = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(logoPNG)
	if err != nil {
		panic(err)
	}
	return b
}()

// hongguo_logo.png is the Hongguo rounded-square badge at 128 pixels.
//
//go:embed hongguo_logo.png
var hongguoLogoPNG []byte

// hongguoLogo is the Hongguo mode icon, shown in the top-left brand switcher
// and Hongguo views.
var hongguoLogo = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(hongguoLogoPNG)
	if err != nil {
		panic(err)
	}
	return b
}()

// bili_logo.png is the Bilibili rounded-square badge at 128 pixels, drawn from
// resources/bilibili-icon.svg.
//
//go:embed bili_logo.png
var biliLogoPNG []byte

// biliLogo is the Bilibili mode icon, shown in the top-left brand switcher and
// brand menu.
var biliLogo = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(biliLogoPNG)
	if err != nil {
		panic(err)
	}
	return b
}()

// netease_logo.png is the NetEase Cloud Music rounded-square badge at 128 pixels,
// drawn from resources/netease-icon.svg.
//
//go:embed netease_logo.png
var neteaseLogoPNG []byte

// neteaseLogo is the NetEase Cloud Music mode icon, shown in the top-left brand
// switcher and brand menu.
var neteaseLogo = func() *ui.Bitmap {
	b, err := ui.DecodeBitmap(neteaseLogoPNG)
	if err != nil {
		panic(err)
	}
	return b
}()
