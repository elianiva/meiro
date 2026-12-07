package main

import (
	"github.com/egoist/mygo/ui/command"

	"github.com/elianiva/meiro/internal/keymap"
)

// commandPalette lists every shortcut action with the key the user bound to
// it. Choosing one runs the same action the key does. Call it once in the
// view: the items follow the palette's Open signal, the key map and the
// open player.
func (a *app) commandPalette() {
	items := deriveFunc(func() []command.Item {
		var items []command.Item
		if !a.palette.Open.Get() {
			return items
		}
		keys := a.keyMap()
		for _, info := range keymap.Actions {
			if info.Action == keymap.Palette || info.Action == keymap.ClosePlayer && !a.nowPlaying.open {
				continue
			}
			item := command.Item{ID: string(info.Action), Title: info.Title, Detail: info.Group, Keywords: info.Group}
			if b, ok := keys.Primary(info.Action); ok {
				item.Shortcut = command.Shortcut{Mods: b.Modifiers(), Key: b.Key}
			}
			items = append(items, item)
		}
		return items
	}, nil, a.t.keyboard, a.t.panel)
	a.palette.Label, a.palette.Placeholder = "Commands", "Type a command"
	command.Palette(a.palette, items, func(id string) {
		a.perform(keymap.Action(id))
		a.sync()
	})
}
