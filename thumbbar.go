package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"

	"github.com/egoist/mygo"
)

// thumbBarState is what the taskbar preview's buttons show: previous, play or
// pause, and next.
type thumbBarState struct{ track, playing bool }

var thumbIcons struct{ prev, next, play, pause []byte }

// thumbGlyph draws a 32x32 white glyph on a clear ground from filled
// rectangles and a triangle, so the app ships no image files for it.
func thumbGlyph(rects []image.Rectangle, tri [3]image.Point) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	white := color.NRGBA{255, 255, 255, 255}
	for _, r := range rects {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				img.Set(x, y, white)
			}
		}
	}
	if tri != [3]image.Point{} {
		// tri is a right-pointing triangle: its left edge, then its tip.
		for y := tri[0].Y; y < tri[1].Y; y++ {
			mid := (tri[0].Y + tri[1].Y) / 2
			half := (tri[2].X - tri[0].X) * (min(y-tri[0].Y, tri[1].Y-1-y) + 1) / (mid - tri[0].Y + 1)
			for x := tri[0].X; x < tri[0].X+half && x < 32; x++ {
				img.Set(x, y, white)
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

func thumbIconSet() {
	if thumbIcons.play != nil {
		return
	}
	bar := func(x int) image.Rectangle { return image.Rect(x, 8, x+4, 24) }
	thumbIcons.play = thumbGlyph(nil, [3]image.Point{{10, 8}, {10, 24}, {24, 16}})
	thumbIcons.pause = thumbGlyph([]image.Rectangle{bar(10), bar(18)}, [3]image.Point{})
	// The skip glyphs are a bar and a triangle; the triangle for previous is
	// the same one mirrored by drawing the bar at the other side.
	thumbIcons.next = thumbGlyph([]image.Rectangle{image.Rect(22, 8, 25, 24)}, [3]image.Point{{7, 8}, {7, 24}, {21, 16}})
	thumbIcons.prev = mirrorPNG(thumbIcons.next)
}

func mirrorPNG(data []byte) []byte {
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	b := src.Bounds()
	dst := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(b.Max.X-1-(x-b.Min.X), y, src.At(x, y))
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, dst)
	return out.Bytes()
}

// syncThumbBar shows previous, play or pause and next under the taskbar
// button's preview on Windows, and does nothing elsewhere.
func (a *app) syncThumbBar() {
	d := a.desktop
	if d == nil || d.win == nil || runtime.GOOS != "windows" {
		return
	}
	state := thumbBarState{track: a.current.Peek().VideoID != "", playing: a.player.Playing()}
	if d.thumbSet && d.thumbShown == state {
		return
	}
	thumbIconSet()
	playIcon, label := thumbIcons.play, "Play"
	if state.playing {
		playIcon, label = thumbIcons.pause, "Pause"
	}
	off := !state.track
	err := d.win.SetThumbBar([]mygo.ThumbButton{
		{Icon: thumbIcons.prev, ToolTip: "Previous track", Disabled: off, Click: func(*mygo.ThumbButton, *mygo.Window) { a.update(a.previous) }},
		{Icon: playIcon, ToolTip: label, Disabled: off, Click: func(*mygo.ThumbButton, *mygo.Window) { a.update(a.togglePlay) }},
		{Icon: thumbIcons.next, ToolTip: "Next track", Disabled: off, Click: func(*mygo.ThumbButton, *mygo.Window) { a.update(a.advance) }},
	})
	if err == nil {
		d.thumbSet, d.thumbShown = true, state
	}
}
