package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/elianiva/meiro/internal/keymap"
)

// commandPalette lists every shortcut action with the key the user bound to
// it. Choosing one runs the same action the key does.
func (a *app) commandPalette(c *ui.Context) {
	var items []command.Item
	if a.palette.Open {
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
	}
	a.palette.Label, a.palette.Placeholder = "Commands", "Type a command"
	if id, ok := command.Palette(c, &a.palette, items); ok {
		a.perform(keymap.Action(id))
	}
}
