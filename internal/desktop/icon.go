package desktop

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed icon_app.png
var embeddedAppIconPNG []byte

//go:embed icon_tray_zh.png
var embeddedTrayZhPNG []byte

//go:embed icon_tray_en.png
var embeddedTrayEnPNG []byte

var (
	brandIconOnce sync.Once
	brandIconSrc  ui.ImageSource
)

// AppIconPNG returns the crisp 128×128 anti-aliased app icon PNG.
func AppIconPNG() []byte { return embeddedAppIconPNG }

// TrayIconPNG returns the crisp 64×64 anti-aliased Chinese-mode tray icon PNG ("中").
func TrayIconPNG() []byte { return embeddedTrayZhPNG }

// TrayIconEnPNG returns the crisp 64×64 anti-aliased English-mode tray icon PNG ("A").
func TrayIconEnPNG() []byte { return embeddedTrayEnPNG }

// BrandIcon returns the cached MyGo ui.ImageSource for the sidebar titlebar header.
func BrandIcon() ui.ImageSource {
	brandIconOnce.Do(func() {
		if len(embeddedAppIconPNG) > 0 {
			if bmp, err := ui.DecodeImage(embeddedAppIconPNG); err == nil {
				brandIconSrc = bmp
			}
		}
	})
	return brandIconSrc
}
