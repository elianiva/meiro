package m3

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type SearchSpec struct {
	Value           *ui.Signal[string]
	Placeholder     string
	Key             any
	Focus           *ui.Element
	Height          float32
	MaxWidth        float32
	Container       Source
	TrailingPadding float32
	Dismiss         bool
	Underline       bool
	NoClear         bool
	// AutoComplete says what the field suggests, for assistive technology:
	// ui.AutoCompleteList where a popup of suggestions follows the text.
	AutoComplete ui.AutoComplete

	// OnSubmit runs on Enter, OnChange as the user edits the text, OnClear
	// after the clear button emptied it, OnDismiss from the back button, and
	// OnFocus as the focus enters or leaves the bar.
	OnSubmit  func()
	OnChange  func()
	OnClear   func()
	OnDismiss func()
	OnFocus   func(focused bool)
}

func call(fn func()) {
	if fn != nil {
		fn()
	}
}

func SearchBar(spec SearchSpec) (bar, field ui.Element) {
	sc := palette()
	height := spec.Height
	if height == 0 {
		height = 56
	}
	if spec.Key == nil {
		spec.Key = "search-bar"
	}
	bar = ui.Row().Key(spec.Key).Style(s.Height(height), s.Gap(12), s.Align(s.Center), s.Grow(1))
	if spec.MaxWidth > 0 {
		bar.Style(s.MaxWidth(spec.MaxWidth))
	}
	hovered := ui.NewSignal(false)
	bar.OnHover(func(in bool) { hovered.Set(in) })
	lineColor := func() s.Color {
		switch {
		case bar.FocusWithin():
			return sc().Primary
		case hovered.Get():
			return sc().OnSurfaceVariant
		}
		return sc().Outline
	}
	if spec.Underline {
		bar.Style(s.PaddingX(8), s.Cursor(s.CursorText))
	} else {
		containerOf := func() s.Color {
			if spec.Container != nil {
				return spec.Container()
			}
			return sc().SurfaceContainerHigh
		}
		bar.Style(s.PaddingX(16), s.Radius(Full), s.BorderWidth(2), s.Cursor(s.CursorText), Fade(EffectsFast),
			s.BorderColor(func() s.Color {
				if bar.FocusWithin() {
					return sc().Primary
				}
				return s.Color{}
			}),
			s.Background(func() s.Color {
				container := containerOf()
				switch {
				case bar.FocusWithin() && spec.Container != nil:
					return Layer(container, sc().OnSurface, 0.08)
				case bar.FocusWithin():
					return sc().SurfaceContainerHighest
				case hovered.Get():
					return Layer(container, sc().OnSurface, StateHover)
				}
				return container
			}))
	}
	if spec.OnFocus != nil {
		ui.Watch(bar.FocusWithin, func(v, _ bool) { spec.OnFocus(v) })
	}
	bar.Children(func() {
		if spec.Dismiss {
			IconButton(IconButtonSpec{Icon: IconArrowBack, Label: "Close the search", Size: ExtraSmall32, Key: "dismiss", OnClick: func() { call(spec.OnDismiss) }})
		} else {
			ui.Icon(IconSearch).Style(s.FontSize(24), s.TextColor(func() s.Color { return sc().OnSurfaceVariant }))
		}
		input := ui.TextInputBase(spec.Value).Placeholder(spec.Placeholder)
		input.OnSubmit(func() { call(spec.OnSubmit) })
		if spec.AutoComplete != ui.AutoCompleteNone {
			input.AutoComplete(spec.AutoComplete)
		}
		field = input.Key("input").Label(spec.Placeholder).
			Style(s.Grow(1), s.MinWidth(0), s.FontSize(16), s.TextColor(func() s.Color { return sc().OnSurface }), s.Padding(0, spec.TrailingPadding, 0, 0)).FocusRing(false).
			OnChange(func() { call(spec.OnChange) })
		if spec.Focus != nil {
			field.Ref(spec.Focus)
		}
		if !spec.NoClear {
			ui.Show(func() bool { return spec.Value.Get() != "" }, func() {
				IconButton(IconButtonSpec{Icon: IconClose, Label: "Clear search", Size: ExtraSmall32, Key: "clear", OnClick: func() {
					spec.Value.Set("")
					call(spec.OnClear)
				}})
			})
		}
		if spec.Underline {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
				s.Height(func() float32 { return pick(bar.FocusWithin(), float32(2), 1) }),
				s.Background(lineColor)).PassThrough(true)
		}
	})
	return bar, field
}
