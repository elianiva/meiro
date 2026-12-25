package m3

import "github.com/egoist/mygo/style"

// Source is a color that follows the theme: a function read in a binding
// (s.Background(sc.Primary), s.TextColor(sc.OnSurface)), so the element it
// styles takes the new color in place, glide included, and is not made
// anew when the theme changes.
type Source = func() style.Color

// Roles are the colors of the theme an element follows, each a Source.
// Take them with Live where you build, and give them to attributes; calling
// it bakes nothing.
type Roles struct {
	Dark func() bool

	Primary, OnPrimary, PrimaryContainer, OnPrimaryContainer, Secondary, SecondaryContainer, OnSecondaryContainer, Tertiary, Error, ErrorContainer, OnErrorContainer, Surface, OnSurface, OnSurfaceVariant, SurfaceContainerLow, SurfaceContainer, SurfaceContainerHigh, SurfaceContainerHighest, OutlineVariant, Scrim Source
}

// Live is the colors of the theme the element being made follows.
func Live() Roles {
	th := source()
	return Roles{
		Dark:                    func() bool { return th().Scheme.Dark },
		Primary:                 func() style.Color { return th().Scheme.Primary },
		OnPrimary:               func() style.Color { return th().Scheme.OnPrimary },
		PrimaryContainer:        func() style.Color { return th().Scheme.PrimaryContainer },
		OnPrimaryContainer:      func() style.Color { return th().Scheme.OnPrimaryContainer },
		Secondary:               func() style.Color { return th().Scheme.Secondary },
		SecondaryContainer:      func() style.Color { return th().Scheme.SecondaryContainer },
		OnSecondaryContainer:    func() style.Color { return th().Scheme.OnSecondaryContainer },
		Tertiary:                func() style.Color { return th().Scheme.Tertiary },
		Error:                   func() style.Color { return th().Scheme.Error },
		ErrorContainer:          func() style.Color { return th().Scheme.ErrorContainer },
		OnErrorContainer:        func() style.Color { return th().Scheme.OnErrorContainer },
		Surface:                 func() style.Color { return th().Scheme.Surface },
		OnSurface:               func() style.Color { return th().Scheme.OnSurface },
		OnSurfaceVariant:        func() style.Color { return th().Scheme.OnSurfaceVariant },
		SurfaceContainerLow:     func() style.Color { return th().Scheme.SurfaceContainerLow },
		SurfaceContainer:        func() style.Color { return th().Scheme.SurfaceContainer },
		SurfaceContainerHigh:    func() style.Color { return th().Scheme.SurfaceContainerHigh },
		SurfaceContainerHighest: func() style.Color { return th().Scheme.SurfaceContainerHighest },
		OutlineVariant:          func() style.Color { return th().Scheme.OutlineVariant },
		Scrim:                   func() style.Color { return th().Scheme.Scrim },
	}
}

// Alpha is c with its alpha scaled, following the theme.
func Alpha(c Source, a float32) Source {
	return func() style.Color { return c().Alpha(a) }
}

// Mix is c mixed with o by t, following the theme.
func Mix(c, o Source, t float32) Source {
	return func() style.Color { return c().Mix(o(), t) }
}

// Const is a color that does not follow the theme, as a Source.
func Const(c style.Color) Source { return func() style.Color { return c } }
