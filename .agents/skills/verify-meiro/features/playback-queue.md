# Playback and queue

A user plays a track, controls the player bar, edits the queue, and finds the same queue after a restart. A failing track says why and the queue moves on.

## Sub-features

- `play-click` plays the clicked track and fills the player bar.
- `play-queue` adds, removes, reorders and clears queue items from the panel and menus.
- `play-queue-pointer` adds a track to the queue, or takes one out, from the button under the pointer and from a sideways swipe with Shift held.
- `play-modes` covers repeat (off, queue, track) and shuffle.
- `play-seek` seeks, and hands over at the end of a track.
- `play-fail` shows a readable reason, skips up to `maxSkips`, and retries on Play.
- `play-autoplay` queues recommendations when the queue runs out.
- `play-skip-disliked` optionally skips tracks known to be disliked when advancing; explicit selections still play and unknown ratings are not skipped.
- `play-resume` restores the queue paused after a restart.
- `play-volume` keeps the mute button visible in narrow windows and reveals
  the vertical volume slider on hover.
- `play-speed` picks the speed from the player's overflow menu, in the bar, Now
  Playing and the tray mini player. The menu's `Playback speed` row opens the
  speeds; the row and the kebab's tooltip name the speed in force, each kind of
  track keeps its own, and Settings has no card for it.
- `play-mini` shows and controls the mini player.
- `play-mini-navigation` opens an artist page from the mini player's track menu and returns to the main window.
- `play-metadata-links` opens individually linked artists and albums from the main player bar and Now Playing. Hover underlines names; Tab/Enter activates them. Now Playing closes with its usual animation before navigating. Audio, queue and position continue unchanged. Unknown destinations remain plain text; the notch and tray mini player retain their existing metadata presentation.
- `play-real-audio` decodes real audio through ffmpeg on the null device.

## How to get to it (user POV)

- Click a track row. Click `Play` or `Shuffle` on an album, playlist or artist page.
- Use the player bar buttons `Shuffle`, `Previous`, `Next`, `Repeat`, `Mute`, and the `Position` and `Volume` sliders.
- In a narrow window, hover `Mute` to reveal the vertical `Volume` slider;
  move onto the slider and drag it to adjust playback without losing the panel.
- Click `Up next` in the player bar, or `Open the player`, to open the player panel with `Up next`, `Lyrics` and `Related`.
- Click `Playback speed: 1×` in the player bar, in Now Playing or in the tray mini player, click the `Playback speed` row of the menu, and choose a speed from 0.5× to 3×.
- Open the tray mini player from the tray icon on macOS and Windows. On Linux, click the tray icon (KDE) or choose `Mini player` from its menu (GNOME), or `Open Meiro` to restore the main window.
- In the mini player's queue, right-click a track and choose `Go to artist`. The flyout closes and the main window shows that artist's page.
- Right click a track for `Play next` and `Add to queue`.
- Hover a song row to show its Play next and add-to-queue buttons; its length
  sits at the row's right edge, and the three-dot menu takes the length's place
  under the pointer. Hover a queue row to show the cross that takes the track
  out. Shift-drag a row sideways to do the same with a swipe; a drag without
  Shift leaves it alone.
- In the main player, click an artist or album name below the track title to open its page. Back returns to the page you came from. Metadata can use two lines; clipped links show their full name in a tooltip.
- In `Up next`, Cmd-click on macOS or Ctrl-click on Windows/Linux to select
  several tracks; Shift-click extends the selection. Drag a selected row to
  reorder the group, or right-click a row and choose `Remove N tracks`.
  The selection highlight follows the active theme, and the track playing is
  not removed.
- Press `Space`, `Cmd+Shift+L`, `Cmd+Shift+J`, `Cmd+Shift+R`, `Cmd+Shift+S`.

## Driving it with the headless tester

Preconditions:

- Use `a, r := playbackApp(t)`. It sets `AutoPlay` off and resolves streams through `r`, so a click needs no yt-dlp. Set `r.file` to a tone for real audio, as `TestPlayingATrackThroughToTheEnd` does with `ffmpeg -f lavfi -i sine=duration=1`.
- `a.router.Push("/album/MPREb_test")`, `tt := ui.NewTester(a.view, 1000, 700)`.

- **Play.** `p.click("Album Track One", "playing")`. `r.asked("vid-3")` is true and the player bar shows the title.
- **Narrow volume.** Set `a.current` to a seeded track, make a 920x700
  `ui.NewTester(a.view, ...)`, and record the idle player bar. Move over
  `Mute` and record again: `Volume` appears with a taller-than-wide bound.
  Move onto and drag the slider, assert `a.volume` changes, then move away and
  check the slider closes. At 1280 pixels wide, `Volume` is horizontal and
  visible without hovering.
- **Next.** `p.click("Next", "next")`. The seeded album has one track, so Next stays on `vid-3`. Use a longer queue to see it move, and assert `a.current.VideoID`.
- **Queue panel.** `p.click("Up next", "bar")`, then check `a.nowPlaying.open`. The panel draws in its own view. Make a second window with `panel := newProof(t, ui.NewTester(a.nowPlayingView, 1000, 700))` and call `panel.step`. It shows `Lyrics`, `Related` and `Clear queue`. The header reads `Playing from` and the playlist on one line, and the source, `Auto-play` and the count sit the same distance apart. A row's length sits at its right edge; hovering the row puts the three-dot menu in the length's place beside the cross. To edit, right-click a row (`tt.RightClickAt` its middle) and choose `Remove from queue`, or click `Clear queue`, as `TestEditingTheQueueFromItsPanel` does. The queue's own rows and the song's actions share one height, so the menu's gaps match.
- **Pointer queue edits.** Hover a row with `tt.Move` and click `Add <title> to
  queue`, or `Remove <title> from queue` in the queue. For the swipe, set
  `a.swipeMods = 0` (the tester sends no modifiers with the pointer), then
  `tt.Press`, `tt.Move` past `swipeCommit` twice, `tt.Release`. Mirror
  `swipe_test.go`. The row of the track playing offers neither: it stays in the
  queue.
- **Add while Auto-play plays recommendations.** Play a chosen queue with Auto-play on, advance into a generated track, then add another track. It joins the queue after the track playing and before the remaining generated tracks; adding two keeps their order. Recommendations that have played, including the one playing, fold into the queue above the Recommended heading, which keeps only the recommendations still to come. Mirror `TestQueueAddsAfterAGeneratedCurrent` and `TestPlayedRecommendationsFoldIntoTheQueue`.
- **Failure.** Set `r.err["bad"] = errors.New("Video unavailable")` before the click. The bar shows `This track is no longer available.` or the skip notice.
- **Real audio.** Make a tone with `ffmpeg -f lavfi -i sine=duration=3`, set `r.file`, click the track, then loop `a.poll()` and `time.Sleep(10ms)` until `a.player.Position()` passes 500ms and `a.player.Playing()` is true. Then `p.step("heard")`. Verified: position reaches 700ms in under half a second.
- **Resume.** Mirror `TestPlaybackResumesWhereItWasLeft`. A second app on the same data comes back paused.
- **Large playlists.** Use `VLPL_paginated` (100 songs then 46 more). Hold `queueRest` through `a.run`: card playback must start with 100 songs before releasing it, then show 146. Starting radio reads only the first page; downloads still read every page. Shuffle must insert late songs after the current song without rearranging played tracks, preserve Play next, keep recommendations last, and restore late songs in playlist order when turned off. Restore a queue with an expired continuation, return HTTP 400, and press Play: clear the token, request recommendations, and do not retry the failed token on Next or save it again.
- **Lyrics.** In the player panel, `Lyrics` loads the first source with timed lines: Better Lyrics (`a.betterLyrics`), YouTube Music, then LRCLIB (`a.lyricsSource`). Both are stubbed to nothing in `newTestApp`. See [lyrics.md](./lyrics.md) for the sources, word sync and seek. A track with timed lines shows `Synced` and `Static` chips; `Static` saves `StaticLyrics`. The lit line follows `a.playbackPosition()`, so set `a.total` as well as `a.scrub`, or the position slider clamps it back to 0. Use a window wider than 1180 to see the panel beside the player.
- **The same song twice.** Right-click a track and `Add to queue`, then play it and open `Up next`: the queue holds the song twice, and only one row is drawn as playing, with the tonal row and the dancing bars. The copy that does not play carries its `Remove … from the queue` button. `a.playingRow(item, songOptions{list: "queue", position: i})` is the rule: a queue row is picked out by its place, every other list by the song's ID.
- **Mini player.** `ui.NewTester(a.miniPlayer, miniWidth, miniHeight)`. `Nothing playing` shows when idle. The artwork, track details, scrubber and transport sit above a compact queue with its source; with a long queue, verify at least `Track e` is visible. Call `a.setMiniShown(true)` to load the panel, as opening the tray player does on macOS and Windows. Check the `Track a` and `Lyrics` bounds to confirm the vertical layout. The Auto-play switch, Clear queue, Open Meiro and Quit use the compact sizes. A queue length ends at its row's right edge, and hovering the row puts the three-dot menu in that place.
- **Speed.** `newTestApp(t)`, `a.queue.restore(...)` and `a.current = a.queue.current()`. The bar, Now Playing and the mini player show the overflow button `Playback speed: 1×` and no `1×` button of their own. Click it, click the `Playback speed` row, click `2×`, then check `a.settings.MusicSpeed` and the label `Playback speed: 2×`. The speeds appear only on that second page. The mini player's `Volume` slider is 224 wide. Settings has no card for the speed: searching `speed` on a fresh app leaves `No settings found`.
- **Open an artist from the mini player.** Call `a.setMiniShown(true)`, build both `a.view` and `a.miniPlayer` testers, then right-click a track in the mini player's queue and click `Go to artist`. The main tester shows the artist page and `a.nowPlaying.miniOpen` is false. The headless tester cannot confirm OS-level window focus.
- **Linux tray.** The AppIndicator menu offers `Mini player`, `Open Meiro` and `Quit`. A click on the icon, which the panel sends as the StatusNotifierItem's Activate, and `Mini player` both open the tray flyout where the desktop places it, since the panel does not report the icon's position; `Open Meiro` restores the main window. The tray also needs the AppIndicator runtime and a StatusNotifier-capable panel; see [Linux troubleshooting](../../../../README.md#troubleshooting).

## Gotchas

- The tester's pointer events carry no modifiers, so a swipe gated on Shift
  needs `a.swipeMods = 0`. Prove the gate with a drag that leaves the queue as
  it was, as `TestADragWithoutTheModifierLeavesTheQueueAlone` does.
- A page keeps its scroll across testers: a scenario that renders the settings page after another window shows no rows. Give a settings scenario a fresh `newTestApp(t)`.
- **Metadata links.** Use `/playlist/VLPL_metadata` in the fake for a song with two artist endpoints and an album in a separate column. Play `Linked Track` with `tonesApp(t, 30)`, then follow `Go to artist: Aurora Vale`, `Go to artist: Guest Artist` and `Go to album: Deep Focus` from both the bar and Now Playing (Tab/Enter too). Assert the route and destination contents, an advancing real player position, unchanged queue/seek version and no new stream resolution. Back must return to the playlist. Next to `Unlinked Track` removes links; Previous restores them, and playback errors still replace metadata. Render the notch and tray player to check neither acquired these links. Persist and reload the queue to verify destinations survive restart. The proof uses the preceding commit and the same canned renderer on both sides, so before fails because the links are absent.
- Player metadata preserves original runs and their IDs. Do not infer destinations from names, put an album ID in a track's `BrowseID` (which changes its primary target), or mutate shared byline parts. Non-credit runs, such as kind and play count, stay plain text.
- The null output consumes audio faster than real time. Keyboard traversal with the race detector can finish a 30 second tone before navigation completes; the metadata regression uses a 600 second tone so natural completion is not mistaken for a navigation interruption.

- Sound is not audible in a proof. "Playing" means `a.player.Position()` advanced and ffmpeg exited cleanly on the null device.
- The app readies the next track ahead of time, so `r.asked` for a later track can be true before it plays. Assert on `a.current.VideoID` and the screen.
- Without `r.file` the stream is a fake path, so the bar shows `Loading` and the position stays `0:00`. That proves what the app decided. A proof of sound needs `r.file`.
- Time based behavior (seek, handover) needs real sleeps. `a.sleep` is inline only for the app's own delays.
