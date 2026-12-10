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

// TextFieldSpec is an outlined text field
// (https://m3.material.io/components/text-fields/specs).
type TextFieldSpec struct {
	Value *ui.Signal[string]
	// Label names the field. It sits in the field while it is empty and
	// unfocused, and in the outline otherwise, so it is always visible.
	Label string
	// Supporting is the text under the field. Error, when it gives text,
	// replaces it and turns the field to the error colour; the field
	// follows it in place.
	Supporting string
	Error      func() string
	// Secret hides the text and adds a button that shows it.
	Secret bool
	// Suffix follows the text, such as a unit; it shows once the label is
	// in the outline.
	Suffix string
	// Lines above 1 make the field a text area that tall.
	Lines int
	// Width fixes the field's width; 0 grows it to fill its row.
	Width     float32
	AutoFocus bool
	Key       any
	// Container is the surface behind the field, which the label cuts the
	// outline with. Default: SurfaceContainerLow.
	Container Source
	OnSubmit  func()
	// OnChange runs as the user edits the text.
	OnChange func()
}

func TextField(spec TextFieldSpec) ui.Element {
	sc := palette()
	container := spec.Container
	if container == nil {
		container = func() s.Color { return sc().SurfaceContainerLow }
	}
	failed := func() bool { return spec.Error != nil && spec.Error() != "" }
	shown := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	col := ui.Column().Key(spec.Key).Style(s.Gap(4), s.MinWidth(0))
	if spec.Width > 0 {
		col.Style(s.Width(spec.Width), s.NoShrink(true))
	} else {
		col.Style(s.Grow(1))
	}
	lines := max(spec.Lines, 1)
	col.Children(func() {
		box := ui.Row().Key("box").Style(s.Height(float32(lines)*BodyLarge.Line+32), s.Radius(ExtraSmall), s.Cursor(s.CursorText),
			s.Align(pick(lines > 1, s.Start, s.Center)))
		box.OnHover(func(in bool) { hovered.Set(in) })
		focused := box.FocusWithin
		floated := func() bool { return focused() || spec.Value.Get() != "" }
		accent := func() s.Color {
			switch {
			case failed():
				return sc().Error
			case focused():
				return sc().Primary
			}
			return sc().OnSurfaceVariant
		}
		box.Style(
			s.BorderWidth(func() float32 { return pick(focused(), float32(2), 1) }),
			s.BorderColor(func() s.Color {
				switch {
				case failed() || focused():
					return accent()
				case hovered.Get():
					return sc().OnSurface
				}
				return sc().Outline
			}))
		box.Children(func() {
			text := s.Of(s.FontSize(BodyLarge.Size), s.TextColor(func() s.Color { return sc().OnSurface }))
			if lines > 1 {
				// A text area scrolls inside its own box; the clipped box
				// around it keeps lines that scroll away off the outline.
				ui.Box().Key("area").Style(s.Grow(1), s.MinWidth(0), s.Padding(16), s.Overflow(s.Clip)).Children(func() {
					area := ui.TextAreaBase(spec.Value).Lines(lines, lines)
					area.OnChange(func() { call(spec.OnChange) })
					area.Key("input").Label(spec.Label).FocusRing(false).Style(s.Width(s.Fill), s.FixedLineHeight(BodyLarge.Line), text)
					if spec.AutoFocus {
						area.AutoFocus()
					}
				})
			} else {
				field := ui.TextInputBase(spec.Value)
				field.Password(func() bool { return spec.Secret && !shown.Get() })
				field.OnSubmit(func() { call(spec.OnSubmit) })
				field.OnChange(func() { call(spec.OnChange) })
				right := float32(16)
				if spec.Suffix != "" || spec.Secret {
					right = 0
				}
				field.Key("input").Label(spec.Label).FocusRing(false).
					Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(16, right, 16, 16), text)
				if spec.AutoFocus {
					field.AutoFocus()
				}
			}
			if spec.Suffix != "" {
				BodyLarge.Style(ui.Text(spec.Suffix), false).Key("suffix").PassThrough(true).
					Style(s.Padding(0, pick(spec.Secret, float32(0), 16), 0, 4), s.NoShrink(true), s.TextColor(func() s.Color {
						return pick(floated(), sc().OnSurfaceVariant, s.Transparent)
					}))
			}
			y := Animate(func() float32 { return pick(floated(), float32(-28), 0) }, EffectsDefault)
			scale := Animate(func() float32 { return pick(floated(), float32(0.75), 1) }, EffectsDefault)
			Text(BodyLarge, spec.Label).Key("label").PassThrough(true).
				Style(s.Position(s.Absolute), s.Left(12), s.Top(16), s.PaddingX(4), s.SingleLine(true), s.Origin(0, 0.5),
					s.Background(container), s.TextColor(func() s.Color {
						if failed() || floated() {
							return accent()
						}
						return sc().OnSurfaceVariant
					})).
				Style(ui.LivePose(ui.AnimatedPose{Y: y, Scale: scale}))
			if spec.Secret {
				ui.Box().Key("trailing").Style(s.Padding(0, 8, 0, 4), s.NoShrink(true)).Children(func() {
					IconButton(IconButtonSpec{
						IconFunc:  func() *ui.SVG { return pick(shown.Get(), IconVisibilityOff, IconVisibility) },
						LabelFunc: func() string { return pick(shown.Get(), "Hide ", "Show ") + spec.Label },
						Size:      Small40, Key: "show",
						OnClick: func() { shown.Set(!shown.Peek()) },
					})
				})
			}
		})
		note := func() string {
			if failed() {
				return spec.Error()
			}
			return spec.Supporting
		}
		ui.Show(func() bool { return note() != "" }, func() {
			BodySmall.Style(ui.Text(note), false).Key("note").Style(s.PaddingX(16), s.TextColor(func() s.Color {
				return pick(failed(), sc().Error, sc().OnSurfaceVariant)
			}))
		})
	})
	return col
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
