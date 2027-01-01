package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/youtube"
)

func TestSubscribeThenUnsubscribeReturnsToStart(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		channel := tear.SampledFrom([]string{fakeArtist, "UCguest"}).Draw(t, "channel")
		name := map[string]string{fakeArtist: "Aurora Vale", "UCguest": "Guest Artist"}[channel]
		a := signedInApp(r)
		a.router.Push("/artist/" + channel)
		tt := newTester(r, a.view, 1000, 700)
		check := func(verb, toast, button string, writes int32, subscribed bool) {
			w := written()
			channels, _ := w.body["channelIds"].([]any)
			endpoint := w.endpoint[strings.LastIndex(w.endpoint, "/subscription/"):]
			r.must(endpoint == "/subscription/"+verb && slices.Equal(channels, []any{channel}) && subscribeWrites.Load() == writes && fakeSaved(fakeArtist) == subscribed && tt.HasText(toast) && slices.Contains(tt.Texts(), button), "%s %s: wrote %s %v (%d), saved %v, texts %q", channel, verb, endpoint, channels, subscribeWrites.Load(), fakeSaved(fakeArtist), tt.Texts())
		}
		r.must(tt.Click("Subscribe") == nil, "%s: no Subscribe button: %q", channel, tt.Texts())
		check("subscribe", "Subscribed to "+name, "Subscribed", 1, true)
		libraryLoads.Store(0)
		a.router.Push("/library")
		tt.Frame()
		r.must(libraryLoads.Load() == 1 && tt.HasText("Aurora Vale Trio"), "library read %d, shows %q", libraryLoads.Load(), tt.Texts())
		a.router.Push("/artist/" + channel)
		tt.Frame()
		r.must(a.page.Peek().subscription == (youtube.Subscription{ChannelID: channel, Subscribed: true}), "%s read back %+v", channel, a.page.Peek().subscription)
		r.must(tt.Click("Subscribed") == nil, "%s: no Subscribed button: %q", channel, tt.Texts())
		check("unsubscribe", "Unsubscribed from "+name, "Subscribe", 2, false)
	})
}

func TestFailedSubscriptionsLeaveNoTrace(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		defer resetFakes()
		channel, initial, signedIn := tear.SampledFrom([]string{fakeArtist, "UCguest"}).Draw(t, "channel"), tear.Bool().Draw(t, "subscribed"), tear.Bool().Draw(t, "signedIn")
		fakeLibrary.Store(fakeArtist, initial)
		name := map[string]string{fakeArtist: "Aurora Vale", "UCguest": "Guest Artist"}[channel]
		a := signedInApp(r)
		if !signedIn {
			a.account.session.Set(nil)
		}
		a.router.Push("/artist/" + channel)
		tt := newTester(r, a.view, 1000, 700)
		if !signedIn {
			r.must(!slices.Contains(tt.Texts(), "Subscribe") && !slices.Contains(tt.Texts(), "Subscribed") && tt.HasText("Artist Track"), "%s signed-out offers to subscribe: %q", channel, tt.Texts())
			subscribed := tear.Bool().Draw(t, "subscription")
			a.page.Peek().subscription = youtube.Subscription{ChannelID: channel, Subscribed: subscribed}
			a.toggleSubscription()
			r.must(subscribeWrites.Load() == 0 && a.page.Peek().subscription.Subscribed == subscribed, "%s signed-out toggled: writes %d", channel, subscribeWrites.Load())
			return
		}
		refuseWrites.Store(true)
		shown, other, prep := "Subscribe", "Subscribed", "Could not subscribe to "
		if initial {
			shown, other, prep = "Subscribed", "Subscribe", "Could not unsubscribe from "
		}
		var held []func()
		run := a.run
		a.run = func(work func()) { held = append(held, work) }
		r.must(tt.Click(shown) == nil && tt.Click(other) == nil, "%s could not click the subscribe button: %q", channel, tt.Texts())
		r.must(len(held) == 1, "%s: pending press queued %d writes", channel, len(held))
		a.run = run
		for _, work := range held {
			work()
		}
		tt.Frame()
		r.must(subscribeWrites.Load() == 1 && a.page.Peek().subscription.Subscribed == initial && !slices.Contains(tt.Texts(), other) && tt.HasText(prep+name) && fakeSaved(fakeArtist) == initial, "%s rejected: writes %d, page %+v, saved %v, texts %q", channel, subscribeWrites.Load(), a.page.Peek().subscription, fakeSaved(fakeArtist), tt.Texts())
	})
}
