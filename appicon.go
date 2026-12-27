package main

import (
	"embed"
	"log"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/settings"
)

//go:embed resources/icon.png resources/icon-alt-circle-blue.png resources/icon-alt-circle-white.png resources/icon-alt-squircle-blue.png resources/icon-alt-squircle-white.png
var appIconsFS embed.FS

type appIconOption struct {
	id    settings.AppIcon
	label string
	file  string
}

var appIcons = []appIconOption{
	{id: settings.AppIconDefault, label: "Default", file: "icon.png"},
	{id: settings.AppIconCircleBlue, label: "Circle Blue", file: "icon-alt-circle-blue.png"},
	{id: settings.AppIconCircleWhite, label: "Circle White", file: "icon-alt-circle-white.png"},
	{id: settings.AppIconSquircleBlue, label: "Squircle Blue", file: "icon-alt-squircle-blue.png"},
	{id: settings.AppIconSquircleWhite, label: "Squircle White", file: "icon-alt-squircle-white.png"},
}

func appIconFile(icon settings.AppIcon) string {
	for _, opt := range appIcons {
		if opt.id == icon {
			return opt.file
		}
	}
	return appIcons[0].file
}

func appIconPNG(icon settings.AppIcon) ([]byte, error) {
	return appIconsFS.ReadFile("resources/" + appIconFile(icon))
}

var (
	appIconPreviewsOnce sync.Once
	appIconPreviews     map[settings.AppIcon]*ui.Bitmap
)

func appIconPreview(icon settings.AppIcon) *ui.Bitmap {
	appIconPreviewsOnce.Do(func() {
		appIconPreviews = make(map[settings.AppIcon]*ui.Bitmap, len(appIcons))
		for _, opt := range appIcons {
			data, err := appIconPNG(opt.id)
			if err != nil {
				log.Printf("loading app icon preview %s: %v", opt.id, err)
				continue
			}
			src, err := ui.DecodeBitmap(data)
			if err != nil {
				log.Printf("decoding app icon preview %s: %v", opt.id, err)
				continue
			}
			appIconPreviews[opt.id] = src
		}
	})
	if src, ok := appIconPreviews[icon]; ok {
		return src
	}
	return appIconPreviews[settings.AppIconDefault]
}

func (d *desktop) setAppIcon(icon settings.AppIcon) {
	if d == nil {
		return
	}
	if !icon.Valid() {
		icon = settings.AppIconDefault
	}
	if d.appIcon == icon {
		return
	}
	// Keep the native multi-resolution bundle/exe icon until the user chooses an alternate.
	if d.appIcon == "" && icon == settings.AppIconDefault {
		d.appIcon = icon
		return
	}
	data, err := appIconPNG(icon)
	if err != nil {
		log.Printf("app icon unavailable: %v", err)
		return
	}
	if err := mygo.App.Dock.SetIcon(data); err != nil {
		log.Printf("updating dock icon: %v", err)
	}
	if d.win != nil {
		if err := d.win.SetIcon(data); err != nil {
			log.Printf("updating window icon: %v", err)
		}
	}
	d.appIcon = icon
}
