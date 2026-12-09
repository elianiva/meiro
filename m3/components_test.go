package m3

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestComponentsMount(t *testing.T) {
	on := ui.NewSignal(true)
	sel := ui.NewSignal(0)
	val := ui.NewSignal("")
	exp := ui.NewSignal(true)
	cur := ui.NewSignal("a")
	val2 := ui.NewSignal(3.0)
	menu := ui.NewSignal(true)
	cs := &CarouselState{}
	tt := ui.NewTester(func() {
		Provide(New(Config{}, false))
		ui.Column().Children(func() {
			Button(ButtonSpec{Label: "Hi", Icon: IconPlay, Kind: Elevated, OnClick: func() {}})
			Button(ButtonSpec{Label: "Hi", Disabled: true, Kind: Outlined})
			a := IconButton(IconButtonSpec{Icon: IconPlay, Label: "x", Kind: FilledIcon, Toggle: true, Selected: true})
			IconButton(IconButtonSpec{Icon: IconPlay, Label: "x", Loading: true})
			FAB(FABSpec{Icon: IconPlay, Label: "go"})
			Chip("c", true, "c")
			IconChip(IconClose, "x", "ic")
			ButtonGroup("g", sel, []string{"A", "B"}, nil)
			Switch(on, "sw")
			Slider(val2, 0, 10, SliderSpec{Label: "s", Wavy: true, Waving: true})
			SearchBar(SearchSpec{Value: val, Placeholder: "p", Dismiss: true})
			SearchBar(SearchSpec{Value: val, Placeholder: "p", Underline: true})
			TextField(TextFieldSpec{Value: val, Label: "Token", Supporting: "s", Secret: true})
			TextField(TextFieldSpec{Value: val, Label: "Server", Error: func() string { return "e" }})
			TextField(TextFieldSpec{Value: val, Label: "Count", Suffix: "songs", Width: 200})
			TextField(TextFieldSpec{Value: val, Label: "Notes", Lines: 3})
			Rail(RailSpec{Items: []NavItem{{ID: "a", Label: "A", Icon: IconHome, Hint: []KeyPart{{Text: "1"}}}, {ID: "b", Label: "B", Icon: IconHome}}, Selected: cur, Expanded: exp})
			Menu(a, menu, 200, func() { MenuItem("one", IconPlay) })
			Carousel(cs, "c", 8, 8, func() { ui.Text("x") })
			Art(nil, 40, 8)
			Avatar("bob", nil, 30)
			LoadingIndicator(24, true)
			Equalizer(18, true, Live().Primary)
			Text(BodyMedium, "hello")
		})
		Snackbars(0)
	}, 800, 900)
	tt.Frame()
	sel.Set(1)
	exp.Set(false)
	cur.Set("b")
	tt.Frame()
	tt.Advance(300 * 1e6)
	tt.Frame()
	cs.Page(1)
	tt.Frame()
	noUntracked(t, tt)
}
