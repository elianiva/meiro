package main

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func (a *app) accountButton() {
	sc := m3.Of().Scheme
	open := ui.NewSignal(false)
	button := ui.ButtonBase().Key("account")
	button.Style(s.Width(48), s.Height(48), s.Radius(m3.Full), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if open.Get() {
				return sc.OnSurface.Alpha(m3.StateHover)
			}
			return s.Transparent
		}),
		s.Hover(s.Background(sc.OnSurface.Alpha(m3.StateHover)))).Label("Account").Tooltip("Account")
	currentSession := func() *session { a.t.account.Get(); return a.account.session }
	// The picture follows the session's details, which can arrive after it.
	type pictureKey struct {
		session *session
		thumb   string
	}
	picture := func() pictureKey {
		cur := currentSession()
		if cur == nil {
			return pictureKey{}
		}
		return pictureKey{cur, cur.details.Thumbnail}
	}
	button.Children(func() {
		region(a, "the account picture", picture, func(k pictureKey) {
			if current := k.session; current != nil {
				a.avatar(current.name(), current.details.Thumbnail, 96, 36)
				return
			}
			ui.Box().Style(s.Width(36), s.Height(36), s.Radius(m3.Full), s.Background(sc.SurfaceContainerHighest), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(m3.IconPerson).Style(s.FontSize(22), s.TextColor(sc.OnSurfaceVariant))
			})
		})
	})
	button.OnClick(func() { open.Set(!open.Peek()) })
	m3.Menu(button, open, 280, func() {
		region(a, "the account menu", currentSession, func(current *session) {
			if current != nil {
				ui.Column().Style(s.Padding(12, 12, 8), s.Gap(2)).Children(func() {
					m3.EmphasizedText(m3.TitleSmall, current.name()).Style(s.SingleLine(true))
					if current.details.Email != "" {
						m3.Text(m3.BodySmall, current.details.Email).Style(s.SingleLine(true), s.TextColor(sc.OnSurfaceVariant))
					}
				})
				ui.Divider()
				a.channelItems(current, open)
			}
			m3.MenuItem("Settings", m3.IconSettings).OnClick(a.on(func() {
				open.Set(false)
				a.navigate(routeSettings)
			}))
			if current != nil {
				m3.MenuItem("Sign out", m3.IconLogout).OnClick(a.on(func() {
					open.Set(false)
					a.signOut()
				}))
			} else {
				m3.MenuItem("Sign in", m3.IconLogin).OnClick(a.on(func() {
					open.Set(false)
					a.openSignIn()
				}))
			}
		})
	})
}

func (a *app) channelItems(current *session, open *ui.Signal[bool]) {
	if len(current.channels) < 2 {
		return
	}
	hasSelectedChannel := false
	for _, channel := range current.channels {
		if channel.Selected && channel.AccountIndex == current.accountIndex {
			hasSelectedChannel = true
			break
		}
	}
	sc := m3.Of().Scheme
	m3.Text(m3.LabelMedium, "Account / channel").Style(s.Padding(12, 12, 4), s.TextColor(sc.OnSurfaceVariant))
	for i, channel := range current.channels {
		name := channelName(channel)
		row := ui.ButtonBase().Key("channel-" + channel.ChannelID + "-" + strconv.Itoa(i))
		row.Style(s.Height(48), s.PaddingX(12), s.Gap(12), s.Align(s.Center), s.Radius(m3.Medium), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color { return m3.StateFill(s.Transparent, sc.OnSurface, false, false, row.FocusVisible()) }),
			s.Hover(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, true, false, false))),
			s.Pressed(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, false, true, false)))).
			Label(name).Disabled(channel.Disabled)
		selected := channel.AccountIndex == current.accountIndex && accountChannelSelected(channel, hasSelectedChannel, current.channel)
		row.Children(func() {
			if selected {
				ui.Icon(m3.IconCheck).Style(s.FontSize(22), s.TextColor(sc.Primary))
			} else {
				ui.Box().Style(s.Width(22), s.Height(22))
			}
			m3.Text(m3.BodyLarge, name).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
		})
		row.OnClick(a.on(func() {
			if selected {
				return
			}
			open.Set(false)
			a.switchChannel(channel, hasSelectedChannel)
		}))
	}
	ui.Divider()
}

func channelName(channel youtube.AccountChannel) string {
	if channel.Name != "" {
		return channel.Name
	}
	if channel.Handle != "" {
		return channel.Handle
	}
	return "that channel"
}

func accountChannelSelected(channel youtube.AccountChannel, hasSelectedChannel bool, current string) bool {
	if hasSelectedChannel {
		return channel.Selected
	}
	return current != "" && channel.ChannelID == current
}

func advancedIcon(open bool) *ui.SVG {
	if open {
		return m3.IconExpandLess
	}
	return m3.IconExpandMore
}
