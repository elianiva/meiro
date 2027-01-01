package m3

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestComponentsMountAtGeneratedWindowSizes(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		on, exp, menu, val2 := ui.NewSignal(true), ui.NewSignal(true), ui.NewSignal(true), ui.NewSignal(3.0)
		sel, val, cur, cs := ui.NewSignal(0), ui.NewSignal(""), ui.NewSignal("a"), &CarouselState{}
		tt := ui.NewTester(func() {
			Provide(New(Config{}, false))
			ui.Column().Children(func() {
				a := IconButton(IconButtonSpec{Icon: IconPlay, Label: "x", Kind: FilledIcon, Toggle: true, Selected: true})
				Rail(RailSpec{Items: []NavItem{{ID: "a", Label: "A", Icon: IconHome, Hint: []KeyPart{{Text: "1"}}}, {ID: "b", Label: "B", Icon: IconHome}}, Selected: cur, Expanded: exp, OnSelect: func(string) {}, OnToggle: func() {}})
				for _, mount := range []func(){
					func() { Button(ButtonSpec{Label: "Hi", Icon: IconPlay, Kind: Tonal, OnClick: func() {}}) }, func() { Menu(a, menu, 200, func() { MenuItem("one", IconPlay) }) },
					func() { FAB(FABSpec{Icon: IconPlay, Key: "go"}) }, func() { Chip("c", true, "c") }, func() { IconChip(IconClose, "x", "ic") },
					func() { ButtonGroup("g", sel, []string{"A", "B"}) }, func() { Switch(on, "sw") }, func() { Slider(val2, 0, 10, SliderSpec{Label: "s", Key: "s", Wavy: true, Waving: true}) },
					func() { SearchBar(SearchSpec{Key: "q", Value: val, Placeholder: "p", Dismiss: true}) }, func() { TextField(TextFieldSpec{Value: val, Label: "Token", Supporting: "s", Secret: true}) },
					func() { TextField(TextFieldSpec{Value: val, Label: "Notes", Lines: 3}) }, func() { Carousel(cs, "c", 8, 8, func() { ui.Text("x") }) },
					func() { LoadingIndicator(24, true) }, func() { Equalizer(18, true, Live().Primary) }, func() { Text(BodyMedium, "hello") },
				} {
					mount()
				}
			})
			Snackbars(0)
		}, tear.Float32Range(320, 1200).Draw(t, "width"), tear.Float32Range(400, 1200).Draw(t, "height"))
		sel.Set(1)
		exp.Set(false)
		cur.Set("b")
		cs.Page(1)
		tt.Advance(300 * time.Millisecond)
		noUntracked(t, tt)
	})
}
