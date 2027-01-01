# Changelog

All notable changes to Meiro are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.9.13] - 2027-01-01

### Changed

- **Up next, Lyrics, and Related slide when you switch between them.** The highlight glides to the tab you choose, and the panel moves the same way. Switches also fade between their on and off colors.
- **Albums stand out from songs in lists.** In search results and suggestions, an album now shows a record sliding out of its cover.

## [0.9.12] - 2027-01-01

### Fixed

- **Covers stay below the player bar and the top bar.** When you closed Now Playing or went back to a page, its covers could jump over both bars for a moment. A cover that a bar partly hides now fades with its page instead of flying into the page it opens.
- **Recommended songs that you add to the queue now play with Auto-play off.** If the same song was already among the recommendations, Meiro treated your copy as a recommendation too and stopped before it.
- **A restart no longer changes what plays next.** With a song in the queue both as your choice and as a recommendation, Meiro could stop at a different place after you opened it again.
- **Turning shuffle off keeps your place in the queue.** With a song in the queue twice, Meiro could jump to the other copy and then play the wrong songs next.
- **Next no longer skips songs after you reorder the queue.** If you chose **Play next** for a song and then moved it down, Meiro jumped straight to it and passed over the songs in between.
- **Double-clicking a song keeps shuffle.** With shuffle on, the second click put the queue back in list order.
- **A song that you pick while Meiro loads recommendations keeps playing.** Meiro skipped it as soon as the recommendations came. **Previous** also works during that wait.
- **A song that you add at the end of the queue plays when recommendations fail to load.** Meiro stopped instead, for example when you were offline.
- **Switching songs quickly no longer leaves you in silence.** A start that you had already replaced could stop the new song.
- **The player and the queue show the same song after Meiro skips blocked artists.** While it loaded more songs, the player could still show an earlier one.
- **A song does not start after you block its artist.** If it was still loading at the end of the queue, it played anyway.
- **Playback goes on when the first recommendations are all blocked songs.** Meiro stopped there. It now asks for more.
- **Shuffle play leaves shuffle as it was when the playlist does not open.** The shuffle button turned on, but the current queue stayed in order.
- **An edit of `accountAudio` in the settings file now applies at once.** Settings showed the new value, but Meiro kept playing audio the old way.
- **You can change your mind while Meiro switches channels.** If you choose the channel you were on again, Meiro stays there. It switched anyway.
- **Meiro no longer loses a scrobble when 2,000 plays wait to be sent.** A song that played during a send could remove an unsent play from the list.
- **A song that you remove and download again keeps its audio.** Meiro could delete the new file along with the old one, and the song then no longer played offline.
- **Listening statistics put each play on the right day after you change time zone.** Plays from your earlier time zone could show on the day before or after.
- **History and statistics show the right dates around a clock change at midnight.** In countries such as Chile, Egypt, and Lebanon, a day could appear under the date before, or as a second **Yesterday**.
- **The log file leaves out secrets in quotes.** Meiro removed `token=...` from its log, but not `"token": "..."`.
- **The log file leaves out session cookies written with a colon.** Meiro removed `SAPISID=...` from its log, but not `SAPISID: ...`.
- **Next leaves the last song of the queue, even while it loads.** The song started anyway and played until the recommendations came.

## [0.9.11] - 2026-12-29

### Added

- **Skip a song from its notification.** On Linux, track notifications now have a **Next** button, if your desktop shows notification buttons.
- **The AppImage updates itself.** Meiro now offers new versions inside the AppImage and replaces the file for you. Download the AppImage by hand one last time to get this. Its file name now ends in `linux-x86_64.AppImage` on Intel and AMD computers.
- **Lyrics credit the person who submitted them.** For lyrics from Unison, **Where these lyrics come from** now names the submitter.

### Changed

- **Newer bundled tools.** Downloads include QuickJS 0.19.0, and the Flatpak runs on GNOME 51, because GNOME no longer updates version 48.

### Fixed

- **Lyrics no longer race ahead of the singer.** Some LRCLIB lyrics squeeze the words of a line into a fraction of the time it takes to sing them. Meiro now lights those songs line by line.
- **Opening the queue again and again no longer uses more memory each time.** Meiro held on to each queue list after you left it.

## [0.9.10] - 2026-12-28

### Fixed

- **Songs no longer skip when YouTube refuses anonymous audio.** With **Play audio as my account** off, YouTube could refuse the audio of several songs in a row, and Meiro skipped each one after three failed retries. If you signed in, Meiro now plays a refused song as your account after the first refusal, and keeps asking anonymously for the others.

## [0.9.9] - 2026-12-28

### Added

- **Speed dial on Home.** When signed in, Home now shows YouTube Music's Speed dial as a scrollable shelf of squircle artwork tiles with overlaid titles above the other shelves.
- **Playlists without an account.** Create, rename, and delete playlists that Meiro keeps on your device, and add or remove songs, without signing in. Find them at the top of the Library. If you sign in, choose **This device** or **YouTube Music** for each new playlist. Meiro saves only the list, and streams the songs as usual.

### Changed

- **Pull to refresh takes a firmer pull.** Pulling up from the top of Home and other pages now requires more scrolling before reloading, so a stray wheel notch no longer refreshes the page, and shows a refresh icon inside the progress indicator as it fills.
- **Line-timed lyrics show up to two seconds sooner.** Meiro shows them as soon as it finds them, and replaces them once if a slower source times every word. The line being sung stays in the middle.
- **Lyrics no longer wait for a source that hangs.** When one lyrics source stopped answering, Meiro threw away what the others had found, took over four seconds and often said that a song had no lyrics. It now shows their lyrics after half a second.
- **The next song's lyrics open at once more often.** Meiro looks them up while the song before plays, but asked for them again when the player and the list disagreed on the length by a second.
- **Songs start without waiting for a new YouTube player.** When YouTube ships a new version of its player, Meiro keeps playing with the one it has and prepares the new version in the background. Before, the next streamed song could wait several seconds, most often with “Audio from account” on.
- **Playing a long queue writes far less to disk.** Meiro used to write the whole queue again about every 10 seconds, only to note how far the song had played. With 10,000 songs that came to about 2 GB an hour. It now writes the queue when the song or the queue changes, and keeps the position in a small file of its own.
- **Fewer requests while recommendations fail.** On the last song of the queue with Auto-play on, Meiro asked YouTube Music for recommendations four times a second while offline or after a reply without songs. It now waits longer between tries, up to 15 seconds after a failed one, up to two minutes after a reply without songs, and as long as YouTube Music asks when it limits requests. Opening Up next, pressing Next, changing the queue, or reaching the end of the song still asks right away.
- **The next song starts at once with loudness normalization on.** Skipping to a cached or downloaded song used to wait for its loudness, up to two seconds on a slow connection. Meiro now asks for it while the song before plays.
- **No more silence between songs with Exclude AI-generated songs on.** Meiro used to ask YouTube about each song only when its turn came, which left a gap of one to four seconds before it, and longer when it skipped several songs. It now asks about the next song while the current one plays, so gapless playback and crossfade work with the setting on. When Meiro skips several songs in a row, one notice names the first of them.
- **Large playlist downloads no longer freeze the window.** With thousands of songs, removing a download, starting or cancelling one, and every song that finished could make Meiro hang, for over ten seconds at 10,000 songs. All of these now stay quick.
- **Seeking in a new song no longer waits for the network.** Once Meiro has the whole song in its audio cache, a seek or a speed change plays from that file at once, also without a connection. Before, this worked only from the second time you played the song.
- **The song you play reaches the audio cache first.** Meiro used to finish downloading every song you had skipped, or a whole episode you had left, before the current song. It now downloads the current song first and the next one after it, so seeking soon stops waiting for the network. If you return to a song you just skipped, its download continues where it stopped.
- **Memory no longer grows with every song.** Meiro now frees the sound of a song when it ends. Before, it kept 0.1 to 0.3 MB of each song until you quit, and up to 2.7 MB with a long crossfade.
- **Going back shows the page at once.** Meiro no longer loads a playlist again when you go back to it after liking a song, after more than five minutes, or after opening another playlist of thousands of songs. You return to the same songs at the same place. Meiro updates a page older than five minutes in the background, and keeps what it shows if you lose your connection.
- **Editing a playlist keeps your place.** After you remove a song from the open playlist or add one to it, Meiro changes the list where you see it. Before, it emptied the list, loaded the whole playlist again, and jumped to the top. Going back to other pages after an edit no longer loads them all again.
- **Removing thousands of songs from the queue no longer freezes the window.** Taking 5,000 selected songs out of a queue of 10,000 took 0.4 seconds, and dropping as many with the AI or blocked artist filter took 0.1 seconds. Both now take a few milliseconds.
- **The Library shows its first items right away.** Meiro used to wait for your whole library before it showed any of it, which took longer the more you had saved. Items now appear as they arrive, and what you already see stays in place. When a part fails, Meiro tries again.
- **Long playlists fill in as they load.** Songs after the first 100 now appear as they arrive instead of all at the end. When a part fails, Meiro tries again, keeps the songs it has, tells you, and lets you go on from there. Playlists of more than 5,000 songs now load in full on slow connections, and so does a playlist you open while another one loads.
- **Home shows at once when you start Meiro.** Meiro keeps the last Home on your computer, shows it right away, even without a connection, and then loads the new one in the background. The new Home waits while you scroll, browse a shelf or use a menu. If Meiro cannot refresh Home, it tells you. Only the account and channel that loaded a Home see it again, and signing out or switching accounts deletes the saved copy.

### Fixed

- **Lyrics found on the second try show up.** For a song listed without a length, the Lyrics tab could keep saying "No lyrics for this song" after Meiro learned the length and found them.
- **Cards keep the colors of your theme.** After another part of the window closed or changed, cards that appeared as you scrolled could take the default purple colors instead of yours.
- **Playlist suggestions can be retried.** If loading more similar songs fails, the retry button requests the same page again.
- **Waiting plays outlast a broken scrobble server.** When ListenBrainz or Last.fm rejected everything Meiro sent, Meiro dropped every play that waited. It now keeps them, and drops a rejected play only after the service accepts a later one.
- **A damaged downloads list no longer costs you the songs.** When Meiro could not read `downloads.json`, a later launch deleted every downloaded song. Meiro now keeps the audio files and saves the damaged list beside them.
- **Downloads survive a power cut.** If the power went out within seconds of a download, Meiro could keep an empty song that never played. Meiro now makes sure the disk has the whole song before it lists the download.
- **Pages and covers load again after a change of network.** After you switched Wi-Fi, reconnected a VPN, or woke your computer from a short sleep, Meiro could keep using a connection that no longer worked, and pages, covers, and new songs failed for up to 15 minutes. Meiro now notices within about 15 seconds, connects again, and loads what you asked for without an error.
- **Going back after a playlist edit shows the edit.** If you left the page before YouTube Music confirmed that you removed a song or created a playlist, going back showed the old songs, or a library without the new playlist. Going back to Home could also offer a playlist that you had deleted.
- **Rating a song updates the Library and Liked Music.** If you rated a song while one of them showed, left, and came back within five minutes, Meiro kept showing the old list. It now loads the list again in the background.

## [0.9.8] - 2026-12-25

### Changed

- **Refused playlist edits share one message.** When YouTube Music refuses to add or remove a song, Meiro now says that the playlist refused the change, followed by the status YouTube sent.

### Fixed

- **The Library keeps what it loaded.** When a later part of your library fails to load, Meiro shows the part it has and says so, instead of replacing it with an error.
- **Plain lyrics name their source again.** Lyrics without timing from the lookup now show where they come from.
- **The RPM installs GTK 4.** It asked for GTK 3 and WebKitGTK, which Meiro no longer uses, and not for the GTK 4.14 that it needs.
- **Saving settings and downloads is safer.** Changing the equalizer or updating a downloaded playlist during a save can no longer write mixed data.
- **AI control no longer fails on pages without a header.** Checking whether an album or playlist is saved could crash when YouTube sent a page with no header.

## [0.9.7] - 2026-12-22

### Changed

- **Quick picks comes first on Home.** Meiro moves Quick picks, which YouTube Music now calls Song mixes, above Listen again and the other shelves, in the song columns with Play all.

## [0.9.6] - 2026-12-22

### Changed

- **Long queues stay smooth.** Opening, scrolling, and editing a queue of 1,000 songs no longer slows down with its length. A step of scrolling is about 30 times faster, and removing a large selection takes a few milliseconds instead of a visible pause.
- **Long playlists use less memory and update faster.** A page with thousands of songs no longer rebuilds its list when nothing in it changed, such as when a download moves on.
- **Turning shuffle off is instant.** Putting a queue of 5,000 songs back in order took over 100 ms and now takes about 2 ms.
- **Playing uses less CPU.** With the equalizer flat, which is the default, Meiro passes the sound through untouched. With bands set, it does less work than before.
- **Large playlists no longer pile up in memory.** Meiro keeps recently opened pages for going back, but now limits how many songs they hold in all.
- **Tracks played as your account start sooner after launch.** Meiro gets YouTube's player ready in the background, so the first track no longer waits up to a second for it. Keeping it ready takes about 16 MB; before, it took about 40 MB once a track needed it.
- **Newer bundled tools.** Downloads include ffmpeg 9.1 and QuickJS 0.18.0.

### Fixed

- **YouTube Music sessions stay signed in during playback.** Meiro now saves refreshed cookies returned by YouTube Music and yt-dlp, sends the full authorization hashes YouTube expects, keeps browser-imported cookies scoped to YouTube Music, and confirms a background session rejection before signing you out.

- **Disliked songs no longer start playback.** With Auto-skip disliked songs on, the play and shuffle buttons on an artist, album or playlist, the radio started from a menu, and a shelf's Play all no longer open with a song you disliked. Before, only the songs that came after the first one were skipped.

- The mini player's Up next list now opens at the song playing, instead of
  staying at the top of the queue.

## [0.9.5] - 2026-12-18

### Fixed

- **Tracks play when YouTube asks for a sign-in.** When YouTube answers "Sign in to confirm you're not a bot" or asks for your age, Meiro now asks again as your signed-in account, even with "Audio from account" off. Before, every track was skipped.
- **Album tracks link to their artist.** When you play from an album or single, the player bar and Now Playing show the artist and the album under the title, and link to their pages, as they do for a song from search. The mini player, the tray tooltip and track notifications show them too.

## [0.9.4] - 2026-12-15

### Added

- **See the time before you seek.** Point at the position bar and a tooltip shows the time under the pointer, in the player bar, Now Playing and the mini player.

### Changed

- **Pull to refresh follows your fingers on a touchpad.** On macOS and Windows precision touchpads, the refresh disc stays while your fingers rest and goes as soon as they lift short of the threshold, instead of after a short wait.
- **The global shortcut has a name.** On Wayland, the desktop's shortcut dialog and settings show Meiro's play/pause shortcut as "Play or pause" instead of its keys.
- **Smaller app.** Meiro no longer includes the web engine loader it never used: about 500 KB smaller on Windows, and no WebKit code on macOS and Linux.
- **Tracks start faster when YouTube holds back the audio link.** Meiro now solves YouTube's challenges itself, in a few milliseconds, instead of running yt-dlp, which took 2 to 6 seconds a track. It prepares each new YouTube player once, with Node.js or the bundled QuickJS, and keeps it, so only the first track after YouTube changes its player waits a few seconds more. yt-dlp is still there when this fails.
- **Tracks start faster with "Audio from account" on.** Meiro asks for the audio as your account and solves YouTube's challenges itself, instead of running yt-dlp with your cookies for every track. yt-dlp still takes over when this fails.
- **Opus audio in the original language.** When YouTube offers a track in several formats, Meiro plays the Opus stream before AAC, and plays the original recording before a dubbed track, even when YouTube's default for your region is the dub.

### Fixed

- The Library always shows the New playlist card, so you can make a playlist when your library is empty or only holds songs.
- Removing a song you added between recommendations moves the divider back above all of them. Before, one recommendation stayed above the divider until the next song started, and a song you added next went in after it.
- **A track that YouTube stops serving comes back sooner.** When YouTube refuses the audio of a track partway through, Meiro now gets a new link from another source instead of asking for the same kind of link again.
- **Replayed tracks start sooner.** Meiro keeps a track's audio link until 10 minutes before YouTube says it expires, usually several hours, instead of asking for a new one after 30 minutes.
- **Space types in text fields again.** Space in the search bar, or any other text field, now types a space instead of doing nothing.
- **Volume is kept between launches.** Meiro starts at the volume you left it at instead of going back to 70%.
- A song whose artist has no link keeps its album in the credits.
- Dragging a song in the queue stops at the recommendations divider, so a song you chose never ends up under it and a recommendation never ends up above it.

## [0.9.3] - 2026-12-12

### Changed

- **Lyrics start at the top.** At the start of a song the lyrics sit right below their controls, and the line being sung moves down until it reaches the middle. Only then does the list scroll to keep it there, so no blank space opens above the first line when the second one starts.
- **Now Playing in a tall window.** In a portrait window the artwork and playback controls take the top half and Up next, Lyrics and Related the bottom half, across the full width, instead of squeezing the panel beside the artwork.
- **Now Playing uses a large window.** On a tall, wide window the artwork and its controls grow up to 640 points instead of stopping at 440, and the Up next, Lyrics and Related panel takes about a third of the width instead of a fixed 480, with lyrics lines up to 600 points wide. The buttons beside play and the volume slider grow with the artwork. Smaller windows look as before.
- The MCP setup prompt tells clients to reload MCP servers or start a new session if the tools are still missing.

### Added

- **Like and dislike from the mini player.** When you are signed in, the mini player shows the heart and thumbs down beside the song, as Now Playing does.
- **Mini player from the Linux tray.** Click the tray icon to open the same mini player as on macOS and Windows, or choose Mini player from the tray menu on panels where a click opens the menu. Linux trays do not say where their icon is, so your desktop places the window.
- **Manage your library with AI control.** With AI control on, signed-in users can let local AI clients read library playlists and saved albums, create private playlists, add tracks to private playlists you own, and save collections.

### Fixed

- **The window buttons on Linux show in full.** On KDE Plasma and other desktops with newer GTK, the page covered the top half of the minimise, maximise and close buttons. They now sit in their own band above the page.
- **Synced lyrics match the recording you play.** Lyrics timed for another recording of the song, such as the studio take of a live track, no longer run ahead or behind it. Meiro looks for lyrics timed for the track's own length, then YouTube Music's, and shows the text without timing when none match.
- **The mini player's lyrics follow the song while Now Playing shows them too.** With the lyrics open in both the main window and the mini player, the mini player stopped scrolling to the line being sung.

## [0.9.2] - 2026-12-09

### Added

- **ListenBrainz scrobbling, also to your own server.** In Settings, enter your ListenBrainz user token, or the address of any server that speaks the ListenBrainz API, such as Koito. Meiro sends what is playing and each play by the same rules as Last.fm, and you can use both at once. Plays that could not be sent are kept and retried, also after a restart, and the token is encrypted on disk.

### Changed

- **Text fields follow Material 3.** The playlist name, songs to cache and Cookie header fields keep their label in view while you type, and the songs to cache field shows its error right under it.

## [0.9.1] - 2026-12-08

### Changed

- **Songs start up to 2 seconds sooner with loudness normalization.** Meiro looks up a song's loudness while it finds the audio, instead of before.
- **Player tabs sit in a pill.** Up next, Lyrics and Related share a rounded track in the player and the miniplayer, so the row reads as one control.

## [0.9.0] - 2026-12-08

### Changed

- **Faster, lighter window.** Meiro now runs on the new MyGo 1.0 engine, which redraws only what changed. Idle windows use almost no CPU and scrolling and typing stay smooth. Linux builds move to GTK 4.
- **Lower memory use on Linux.** Meiro gives memory back to the system as it draws and no longer keeps a second copy of its font in memory, about 11 MB less at idle.

## [0.8.5] - 2026-12-05

### Added

- **Command palette.** Press Ctrl+Shift+P (Cmd+Shift+P on a Mac) to search every action, such as Zoom in, Shuffle or Settings, and run it with Enter. Each one shows the key you bound to it.

### Changed

- **Songs glide into place.** When you remove or move a song in the queue, or change a playlist's order, the rows around it slide to their new places instead of jumping.
- **Search loads more results before you reach the end.** The next page starts loading a few rows before the bottom, so the list rarely stops while you scroll.
- **Playback buttons in the Windows taskbar preview.** Hover the taskbar button to go to the previous track, play or pause, or skip to the next.

## [0.8.4] - 2026-11-26

### Added

- **Browse your listening history.** History in the navigation rail lists the songs you played, grouped by day. When you are signed in, it also shows your YouTube Music account history and merges it into the same list, so plays from your phone show up next to plays on this computer.

### Changed

- **A song row keeps its length at the right edge.** In playlists, albums, search results, Up next and the mini player, the length sits against the row's edge, and the three-dot menu takes its place under the pointer.
- **The mini player uses smaller controls.** The Auto-play switch, Clear queue, Open Meiro and Quit are sized for the narrow window.

## [0.8.3] - 2026-11-25

### Changed

- **Disliking the song that is playing skips to the next one.** This matches YouTube Music. Disliking any other song does not change playback.

### Fixed

- **Dislikes in the queue survive a restart.** After reopening Meiro, songs you disliked still show as disliked and Auto-skip disliked songs keeps skipping them. Before, the queue came back without knowing which songs were disliked.

### Added

- **Block artists you never want to hear.** Choose Block artist in a song's menu, or Block on an artist's page, and Meiro skips their songs, removes them from your queue, and hides them from search, recommendations and autoplay. On albums, playlists and artist pages their songs stay in the list, greyed out. A song that only features a blocked artist still plays. Unblock them from the same places or from Settings, where Blocked artists lists everyone you blocked.

## [0.8.2] - 2026-11-25

### Fixed

- **Songs no longer fail when Bun is installed.** yt-dlp cannot use newer Bun versions to solve YouTube's challenges, so every song failed with “The page needs to be reloaded”. Meiro now uses Node.js, or the QuickJS in the full build. Minimal builds need Node.js on `PATH`.

## [0.8.1] - 2026-11-24

### Fixed

- **A late artist lookup no longer shifts a Last.fm scrobble.** When Meiro finds the artist after a track starts, the scrobble keeps the real start time, and the listening before the lookup finishes counts.
- **Repeats count as plays in History and Stats.** Playing the same song again, including repeat-one, adds a new play instead of being skipped.

## [0.8.0] - 2026-11-24

### Added

- **Connect local AI assistants to Meiro.** Turn on AI control in Desktop settings and copy the setup prompt to connect a local MCP client for search, track and collection playback, radio, queue editing, and ratings. MCP clients can read the ratings Meiro knows.
- **The progress bar can be flat again.** Appearance has a Wavy progress bar switch. Turn it off and the position bar stays a flat line instead of a travelling wave. The wave is still on by default, and the choice is saved between runs.
- **Lyrics come from more sources.** Meiro now looks for lyrics in Unison, LyricsPlus and KuGou as well as Better Lyrics and LRCLIB, prefers word-synced results, and keeps YouTube Music as the fallback. A repeat listen reads them from a cache, and the next track's lyrics are fetched while the current one plays.

### Fixed

- **Keep the saved playback position.** Meiro restores it even when the track duration is still unknown.
- **The first lyric starts below its controls.** A song's opening line no longer sits halfway down the lyrics panel with a large blank gap above it.
- **More songs get their lyrics from Better Lyrics.** Better Lyrics keeps some songs under the track's length and others under its artist and title, so a lookup that found nothing one way is now asked the other way too. Songs Meiro used to pass over can show timed lyrics, word by word where Better Lyrics has them.

## [0.7.2] - 2026-11-17

### Changed

- **A queue row keeps its actions beside its length.** The cross that takes a song out of the queue sits just left of the length, and the three-dot menu shows under the pointer as the cross does, with the download mark gone from queue rows.
- **A music list row can play a song next.** Hovering a song in a playlist, album, artist or search result shows Play next beside Add to queue, which queues the song directly after the track playing.

### Fixed

- **Skipping fast no longer leaves yt-dlp running.** A track you skip before its audio is found now stops its yt-dlp and QuickJS processes at once, so playing audio as your account no longer piles them up and spikes the CPU.

## [0.7.1] - 2026-11-14

### Changed

- **A card's cover flies into the page it opens.** Opening an album, playlist, artist or show from a card, or from the card's menu, carries its artwork across the window into the page's larger picture, growing and turning into the corner it takes there, instead of the page arriving with the cover already in place.
- **Home leads with its songs.** Quick picks lists four songs in each of three columns, with a Play all button and paging arrows, instead of a row of album cards. The columns narrow to fit the window.
- **Card shelves sit closer together.** The cards of a shelf keep a smaller gap, so more of a row fits on screen.
- **A new track fades in.** The player's title, artist and cover crossfade to the next song instead of cutting. A cover stays on screen while the next one loads, so the player never flashes a placeholder between tracks.
- **The search suggestions read as a list.** Screen readers announce the panel as a list of options, say which one the arrow keys are on, and hear that the search field completes what is typed.

### Fixed

- **Downloads keep their speed in the background.** Hiding Meiro in the menu bar while songs download no longer lets macOS slow the work: Meiro holds the app at full speed until the last queued track finishes.
- **Missing artwork centers its note.** A cover that has not loaded, or has no picture, centers the music note in its frame instead of setting it in the top half.
- **Playback no longer closes the window on Windows and Linux.** The track notification check called a nil function. A track now plays, or skips with the sign-in message, without a crash.
- **Signing in opens Zen on Windows.** Meiro could not find Zen's Windows install, and Windows reports a Zen default the same way it reports Firefox, so the sign-in opened Firefox instead. Meiro now finds Zen and opens it.

## [0.7.0] - 2026-11-13

### Added

- **Meiro asks before it counts an install.** The first run lets you send one anonymous message with your OS, architecture and the Meiro version, send it as a bare ping, or send nothing. A sent message holds a random ID and nothing about you. Crash reports are a second switch, off by default, which sends a crash to Sentry with secrets and web addresses removed.
- **Meiro starts from a terminal on Linux.** The Debian and Arch packages, and the tarball's `install.sh`, add a `meiro` command, so `meiro` in a terminal opens the app.
- **The media controls show the album.** The media controls on Linux, the status bars, lock screens and desktop widgets that read them, and the macOS Now Playing panel now get the album along with the title, artist and cover. Windows already did.
- **A song in the queue can play next.** The menu on a song in the queue has Play next, which adds it directly after the track playing and leaves the queue as it was, so the same song can be queued twice.

### Changed

- **Track notifications show the cover on Linux.** They now pass the cover to MyGo's own notification image, which also replaces the temporary tray icon Windows used to show it.
- **The Linux packages recommend a CJK font.** A fresh install can have no font for Korean, Chinese or Japanese text, which then drew as nothing. The `.deb` and `.rpm` packages now recommend Noto CJK, which covers all three.
- **Rows name the artist, not the kind of thing it is.** A song in search results read "Song • Ariana Grande & The Weeknd"; it now reads "Ariana Grande & The Weeknd". Album and playlist rows lose their label the same way, so an album in search results reads "Someone • 2019". A line that links no artist keeps YouTube's own wording.

### Fixed

- **The media controls and the listening history name the artist.** Both took the row's whole byline as the artist, so the media controls read "Song • Ariana Grande & The Weeknd", and a song played from an album was filed in the stats under "Ariana Grande & The Weeknd • My Everything • 2014". They now name the artists the song credits.
- **A row adds its track to the queue under the pointer.** Hovering a song in a playlist, album, artist, search result or the player's related list shows an add-to-queue button beside its length, and hovering a row of the queue shows a cross that takes it out. The track playing stays in the queue and offers no cross. The same actions remain in the row's menu for the keyboard.
- **Shift and a sideways drag swipe a row.** Dragging a song row to either side with Shift held adds it to the queue, and dragging a queue row that way takes it out; the row slides aside and uncovers the action as it moves. A drag without Shift leaves the rows as they are, and a drag short of the mark springs back.
- **Playing an artist plays all of their songs.** The Play and Shuffle buttons on an artist's page, and on the artist's card and search result, queued only the handful of songs the page lists and then moved on to recommendations. They now play the artist's whole Songs list, as YouTube Music does, and an artist's card has a button that shuffles it.
- **The queue's menu has even gaps.** Move up, Move down and Remove from queue were taller than the song's other actions, so the space around them looked wider. Every row is now the same height.
- **Logging out keeps your place.** When macOS or Windows logs out or shuts down with Meiro open, Meiro now saves the queue, your place in the track, your settings and the listening history before it exits.

## [0.6.2] - 2026-11-11

### Added

- **A song's menu is shorter.** Copy title, Copy artist and Copy link moved under one Copy row, which opens them on a second page with a back button.
- **Playback details.** The three-dot menu on the playing song's cover, and the player's own three-dot menu, have a Playback details row. It shows how the song's audio was found (the player request, yt-dlp or a file), the yt-dlp arguments, the format and average bitrate, the output device, and whether your account was used. Copy URL copies the stream address.
- **Play audio as your account.** A new switch under Playback in Settings makes yt-dlp sign in with your YouTube account, so YouTube Premium gets its higher bitrate. It is off by default, and a song takes a few seconds longer to start. When yt-dlp finds a YouTube Premium subscription on your account, Meiro offers to turn it on, once.
- **The arrow keys walk the search suggestions.** While the search field shows suggestions, Down and Up highlight them in order, and Enter opens the highlighted one as a click would. Past either end the highlight goes back to the text typed, so Enter searches it. Typing clears the highlight, and Escape closes the suggestions and keeps the text.
- **Settings offers to support the project.** A new Ko-fi card under About and support has a button that opens the tip page in your browser.
- **A song's menu copies its title or artist.** The menu on a song, from a right click or its three-dot button, offers Copy title and Copy artist next to Copy link. Copy artist copies every artist the song credits, and a song whose byline names no artist offers only its title.

### Fixed

- **A song picked from the search suggestions plays its radio.** Picking a song under the search field queued the other songs the text matched around it, and on a playlist's page it asked YouTube Music for that playlist's queue. The song now plays alone with the mix YouTube Music generates for it, as Start radio does. Albums, artists and playlists in the suggestions still open their page.

## [0.6.1] - 2026-11-05

### Added

- **Windows shows what Meiro plays.** The media controls in the volume flyout and on the lock screen, and status bars that read them, show the song's title, artist, album and cover, with its progress. Their play, pause, next, previous and seek controls drive Meiro. The taskbar buttons and the media keys work as before.

### Changed

- **The shelves' cards breathe.** The artwork now runs to the card's edges, the title and subtitle keep the card's 16 DIP gutter instead of 8, and the cards are 160 DIP wide with 16 DIP between them rather than 176 and 4. The play button takes a corner closer to the card's, so it no longer looks wedged into the artwork's curve.

### Fixed

- **The progress handle keeps one width.** On a desktop whose scale is not a whole number, the bar that marks the position in a track rounded to one of two widths as it moved, so it looked to flicker wide and thin. Its edges now land on whole device pixels.
- **Adding to the queue keeps the song after the one playing.** When Auto-play had already moved into recommendations, an added song went back to the original queue behind the track playing, so it never played. It now joins the queue after the current track, and recommendations that have played fold into the queue above the Recommended heading as YouTube Music does.
- **A large playlist loads every song.** YouTube returns the songs after a playlist's first page in a shape Meiro did not follow, so a playlist of several hundred songs stopped after its first pages. The page now follows every page to the end, with a spinner under the songs while the next page arrives.
- **Track notifications stay away while you use Meiro.** A new track no longer shows a notification while the main window or the mini player is in front, and the previous track's notification goes away. Notifications still appear while you are in another app.
- **Downloaded playlists pick up songs added later.** Reopening a downloaded playlist fetches the songs added since it was downloaded, and the Download button counts them until they are saved.
- **Shift+scroll over a shelf scrolls it sideways.** It used to pull the page down to refresh when the page was at its top.

## [0.6.0] - 2026-11-03

### Added

- **Pull a page down to load it again.** Swiping down from the top of Home, Explore or Library loads the page again, as the refresh shortcut does. A ring fills as you pull, and the page loads again when the ring is full. A page scrolled away from its top scrolls back to it instead.
- **Meiro installs with Homebrew on macOS.** `brew install --cask elianiva/tap/meiro` installs the universal build and follows the newest release. The cask clears the download flag that made Gatekeeper refuse the app on the first launch.

### Changed

- **The lyrics read as lyrics.** The line being sung takes the theme's accent colour, the other lines fade with their distance from it, and both ends of the list dissolve into the card instead of being cut by it. The words of a song read at a comfortable width instead of across the whole tab.
- **The Lyrics tab's header is quieter.** A switch turns the timed lines on and off where the Synced and Static chips used to be, and a question mark at the other end of the row explains where the lyrics came from instead of naming the service in the line.
- **A playlist stays recognizable while you scroll.** Once the hero scrolls out of view, the top bar carries the cover, name and the Play, Shuffle and Download actions beside Back, while the global search stays exactly where it is. The cover, name and actions fade in one after another, and scrolling back to the top reverses the stagger and restores the full hero.
- **The search field takes the page's colour.** The top-bar search and the Settings search now use a light tonal fill instead of neutral grey, so they stand out against the header wash while still following the theme.
- **The songs toolbar stays on screen.** Scrolling a playlist past its Songs row used to take the search, Sort and the direction with it. That row now keeps its place at the top of the list while the songs and the sections below scroll under it.
- **Playlist search sits with Sort above the songs.** The search that narrows a playlist now lives in the toolbar with the sort controls instead of beside Play and Shuffle in the hero. It opens as a simple line under the field rather than a filled pill, and still keeps the page filtered to the songs that match. The sort controls beside it are bare buttons too, with no outlined pill around the field or the direction.
- **Shelves no longer draw a scroll bar.** The arrows beside a shelf's title page it, and the wheel and the touchpad still move it sideways. The row of cards ends closer to the section below.
- **The close prompt shows which of its buttons quits.** "Close Meiro" reads as a destructive action on macOS and Linux, and Escape keeps Meiro running on macOS, where it did nothing before.

### Fixed

- **Signing in with Edge on Windows finishes.** The sign-in window stays connected until Meiro reads the session, then closes and removes its temporary profile.
- **Timed lyrics open on the line being sung.** Opening the Lyrics tab during a song left the current line below the middle of the list. It now lands in the middle when the tab opens, as it does when the song moves on.
- **A channel the account menu cannot switch to says why.** A row YouTube lists without the channel it stands for used to close the menu and leave you where you were. It now says that YouTube did not name the channel.
- **The theme follows the album art again.** Meiro takes the colour from the cover the player shows, so the theme changes with each song at any display scaling instead of keeping the last colour.
- **Playing a large playlist before it finishes loading keeps every song.** Playback starts from the first page, and remaining songs join the queue before Auto-play recommendations, mixed into the upcoming songs when shuffle is on. If loading the rest fails, the available songs still play and Auto-play can continue.
- **Auto-play continues after a playlist ends.** When its queue runs out, recommendations start from the final song instead of reopening the original playlist.

## [0.5.2] - 2026-11-01

### Added

- **Choose your YouTube account when importing from a browser.** Meiro shows the Google accounts and channels in your browser session instead of signing in with the first account. Your choice is remembered across restarts and session refreshes, even when YouTube Music omits your email from its account details. Import errors distinguish rejected sessions, missing account details, and an account that does not match your selection.
- **Meiro can skip AI-generated songs.** Turn on Skip AI-generated songs under Settings → Playback. Meiro checks YouTube's AI label before a track starts and skips labelled songs in queues and auto-play. Unlabelled AI music may still play.
- **Word-synced lyrics from Better Lyrics.** Meiro asks Better Lyrics before YouTube Music and LRCLIB, and lights each word of a line as the singer reaches it, so a line fills in as it is sung. The Lyrics tab names the source it used.

### Changed

- **Playback speed sits in the player's overflow menu.** The speed is no longer a button of its own in the player bar, Now Playing or the tray mini player. The overflow (⋮) button opens a menu that shows the speed in force, and its Playback speed row opens the speeds from 0.5× to 3×. The bar has more room and the mini player's volume slider is longer.

### Fixed

- **Songs added to a playlist appear without restarting Meiro.** Adding a song refreshes an open destination playlist and clears stale cached pages before you revisit it.

## [0.5.1] - 2026-10-31

### Added

- **Dislike songs.** Use the player or a song's menu to dislike it, and optionally skip songs known to be disliked in Settings → Playback.
- **Meiro can use matugen's full colour set.** Matugen writes light and dark colours to `colors.json` in Meiro's data folder, and Meiro matches the rest of your desktop exactly without touching `settings.json`. Choose Matugen as the colour source in Settings → Appearance; the README has the template and setup. ([#249](https://github.com/elianiva/meiro/issues/249))
- **Media keys on Windows.** Play, pause, next track, previous track and stop keys control playback from the keyboard, even when Meiro is in the background.

### Changed

- **Colour source is one choice.** Settings → Appearance offers Fixed, Artwork and Matugen in place of the Colour from artwork switch. The colour and palette pickers show only when they apply.

### Fixed

- **The macOS menu bar player returns when the notch is off or unavailable.** Turn off Notch player in Settings > Desktop to use the menu bar icon and mini player. When no display with a notch is available, Meiro switches to the menu bar automatically and returns to the notch when that display comes back. Playback continues, your notch preference is kept, and track notifications stay off.
- **Playback explains when auto-skip reaches only disliked songs.** The player now tells you why it stopped instead of ending silently.
- **Windows track notifications show the song's cover.** They showed Meiro's tray icon instead of the song's artwork.

### Removed

- **The Recap page is gone.** The navigation rail no longer shows Recap, and `/recap` opens the page-not-found message.

## [0.5.0] - 2026-10-30

### Added

- **The volume slider can follow a logarithmic curve.** Turn on Logarithmic volume under Settings → Sound for finer steps at low volumes. It is off by default. ([#245](https://github.com/elianiva/meiro/issues/245))
- **The theme follows settings.json while Meiro runs.** Wallpaper tools such as matugen and pywal can write a new seed colour, and Meiro recolours without a restart. The file is read again a moment after it changes, and a half-written file waits for the next read.
- **Tracks can crossfade.** A new Playback section in Settings fades the end of a song out while the next one fades in. Choose 1 to 12 seconds, and turn it off to go back to gapless playback.
- **The notch closes automatically when you leave it.** Move the pointer away for two seconds to return to the compact player. Moving back cancels the countdown; dragging progress or keeping keyboard focus on a control holds the panel open.
- **Open Now Playing from the notch cover.** Click the large artwork to bring Meiro forward on the current song and collapse the notch, preserving playback position and pause state.
- **Follow artist and album names from the player.** In the main window's player bar and Now Playing, click a linked credit to open its page while music keeps playing. Each credited artist opens separately, and saved queues retain their links.
- **Open Meiro from the notch.** The expanded panel has a small Open Meiro button beside collapse. It brings the main window forward and smoothly returns the notch to its compact size while playback continues.
- **A notch player on macOS.** On a MacBook with a notch, the current cover and an animated playback indicator sit beside the camera. Click either side to open a compact, rounded panel with cover art, track information and synced lyrics side by side. Seek with its progress bar or use previous, play/pause and next without closing the panel. Turn it off in Settings > Desktop.

### Changed

- **Smoother notch transitions on macOS.** The panel expands and contracts with a short fade, reverses smoothly when clicked again, and uses a simple fade with Reduce Motion enabled.
- **Quieter playback on macOS.** Track information stays in the notch, without notification banners or a Meiro menu bar icon. Keep Meiro running when its window closes and reopen it from the Dock.
- **Songs, albums and playlists can be downloaded to play offline.** Choose Download in a song's menu, or on an album or playlist page. The new Downloads page lists what you saved, and it plays without a network. Downloaded songs show a check beside their length. ([#242](https://github.com/elianiva/meiro/issues/242))
- **The sign-in window opens on the Google sign-in page.** It used to open the YouTube Music home page, and you had to find its Sign in button.

### Fixed

- **Large playlists load all their songs.** Songs beyond the first page no longer disappear when YouTube puts their next-page link on the song list.

- **The window buttons on Windows show in the light theme.** The minimise, maximise and close buttons were white on a light window when Windows was dark; they now follow the theme you chose.
- **The tray mini player on Windows has rounded corners.** Its corners no longer show a dark square behind the panel.
- **Compact notch clicks respond reliably.** Clicking the cover or playback indicator opens the panel even when the mouse is held briefly or Meiro gains focus during the click.
- **Reopen Meiro from the notch after closing its window.** On a notched Mac, the notch player keeps the main window available in the background by default. Open Meiro restores it and collapses the notch. Choosing to quit closes the notch as well, and explicit background preferences are respected.
- **The macOS notch gives focus back to the menu bar.** The compact player no longer keeps keyboard focus, and clicking outside an expanded notch releases it without interrupting playback or the collapse animation.
- **Album covers load when following a name from the player.** Albums using YouTube Music's newer page layout now show their own artwork instead of a music-note placeholder.

## [0.4.15] - 2026-10-28

### Fixed

- **Playing a song from the Related tab queues only songs.** Up next used to fill with the playlists, albums and artists listed beside it, which could not play.
- **Playlists, albums, artists and podcasts in the Related tab open when clicked.** Clicking one did nothing; it now opens its page, as it does anywhere else.
- **The Related tab works for podcast episodes.** It said related songs weren't available; it now lists related episodes and suggested podcasts.

### Added

- **Songs and podcast episodes can play faster or slower.** A speed button beside the volume, in the player bar, the full player and the tray's mini player, picks from 0.5× to 3× without changing the pitch. The track goes on from where it was. Music and podcasts each remember their own speed, so speeding up an episode leaves your songs at the pace you chose for them.

### Changed

- **Podcast episodes show their details instead of lyrics.** The player's Lyrics tab becomes Details for an episode, as on YouTube Music: views, date and length, the title, the show and the full description. Chapter timestamps jump to that point in the episode, links open in the browser, and the show's name opens its page.
- **Your YouTube Music and Last.fm sessions are encrypted on disk.** The key is in your system's credential store: the Keychain on macOS, the Secret Service (such as GNOME Keyring or KWallet) on Linux, and the Credential Manager on Windows. A session that an earlier version saved is encrypted the first time Meiro reads it, so you stay signed in. On macOS, the first launch after an update asks once to use the key: choose **Always Allow**. On a Linux system without a credential store, the sessions stay in files only your user can read.
- **Songs start sooner, without a memory spike.** Meiro asks YouTube for a song's audio itself, in a fraction of a second, and only runs yt-dlp when that fails. yt-dlp used to run for every song, taking about two seconds and 70 MB of memory each time, twice when the next song was readied at the same time. Meiro also no longer runs yt-dlp at launch to read its version.
- **Meiro uses less memory for artwork.** Covers are kept at the size your screen shows them, so on a screen at 100% scaling a cover holds as little as a quarter of the pixels it used to, and Meiro keeps half as many covers in memory as before. Hiding or minimizing the window lets go of them until you open it again. Where Meiro draws with the GPU, as on a Mac, a cover's pixels are kept only once, by the GPU.
- **The wavy progress bar and the dancing bars hold still when your system asks for reduced motion.**

## [0.4.14] - 2026-10-28

### Fixed

- **Unmuting brings back the volume you had.** It no longer jumps to 40% when the volume was lower.
- **The Flatpak can sign in with your browser.** Import from a browser reads the profiles of your Chrome, Brave, Edge, Helium, Firefox or Zen, and the keyring that unlocks Chromium cookies. Sign in with a browser window needs one permission the Flatpak does not ask for by default: the dialog shows the `flatpak override` command that grants it, with a button to copy it. After you run it and restart Meiro, the window opens your default browser, whether you installed it natively, with Flatpak or with Snap.

## [0.4.13] - 2026-10-28

### Added

- **Meiro is available as a Flatpak.** Releases include a `.flatpak` for Linux `amd64` and `arm64`, in the full build. Install it with `flatpak install --user`.
- **Pages can be refreshed from the keyboard.** Cmd/Ctrl with `R` loads Home, Explore or Library again instead of showing what was kept. Settings > Keyboard can rebind it.
- **Meiro has a website.** It shows what Meiro is, what it does, a player you
  can play with, and the download links, in a light or dark theme.

### Fixed

- **Go to artist is in the menu of a video from the queue.** A video whose
  channel the queue links, as an uploaded video does, had no such item.

## [0.4.12] - 2026-10-28

### Changed

- **Clicking the playing track in the queue pauses or resumes it.** It used to start the track again from the beginning.

### Fixed

- **Adding a song a playlist already holds says so.** The picker used to keep itself open over YouTube's raw failed status. It now closes and tells you the song is already in that playlist.
- **Choosing a search suggestion from another page opens the search.** Clicking a suggested query used to run the search without leaving the page, so it looked like nothing happened until you opened Search. It now shows the search page with the results, as pressing Enter does.

## [0.4.11] - 2026-10-27

### Added

- **The interface can be zoomed.** Settings > Appearance has a Zoom control that makes everything larger or smaller, from 80% to 200%. The window keeps its size, and text, icons and artwork stay sharp at the new size. Cmd/Ctrl with `=` and `-` zoom anywhere, and with `0` go back to 100%. The three keys are shortcuts like any other, so Settings > Keyboard can rebind them.

### Changed

- **Moving elements are painted at a steadier rate.** The loading indicator, the dancing bars beside the playing track and the wavy progress bar now redraw about 60 times a second, aligned to the screen's refresh, instead of on a timer that drifted against it. They also redraw on their own, so the rest of the window costs nothing while they move, and a display that can refresh less often does.

### Fixed

- **Closing a full-screen window to the tray on macOS leaves the desktop.** The window used to stay as a black full-screen space. It now leaves full screen, hides, and comes back full screen the next time you open it.
- **A dialog taller than the window scrolls.** The sign-in dialog no longer runs past the bottom of a short window, so its buttons stay reachable.
- **Smaller platform fixes arrive with the toolkit update.** On macOS, Meiro no longer starts the AutoFill helper, which used CPU and could stall scrolling, and Cmd-Q always quits. On Windows, a window hidden to the tray no longer costs a second of work on each frame, and short button labels are no longer cut off with an ellipsis. On Linux, closing the window from its own title bar no longer crashes, and the first click on the tray icon works.

## [0.4.10] - 2026-10-24

### Added

- **Windows track notifications show the current cover art.** A missing or invalid cover falls back to Meiro's coloured app icon.

### Fixed

- **Discord and the window title show the artist of a track whose row links none.** Some track rows name the artist as plain text, so Discord left the member list as Meiro and the title dropped the artist. Both now fall back to the byline the player shows.
- **Long podcast episodes play without buffering.** YouTube slowed long episodes down to barely faster than they play, so a dip in the network meant silence. Meiro now fetches them at full speed, and saves them to the audio cache in seconds instead of giving up partway. Faster playback needs a recent ffmpeg, which the full build includes.
- **Times beside the position slider stay on one line.** For tracks and episodes over an hour, the elapsed time and length no longer break onto a second line.

### Changed

- **The navigation rail keeps each destination anchored as it opens: icons shift down within their rows as labels fade between stacked and inline layouts, the menu glyph rotates, and the page moves with the rail.**

## [0.4.9] - 2026-10-23

### Added

- **The window title names the song while it plays.** The taskbar preview and the window switcher show "Artist - Title", and go back to "Meiro" when playback pauses or stops.

### Fixed

- **The "Close Meiro?" prompt on Windows takes the first click.** Choosing "Minimize to tray" or "Close Meiro" works straight away instead of needing two or three clicks.

### Changed

- **Linux desktop widgets get higher-resolution cover art.** MPRIS requests a larger image when the cover URL supports it.
- **The macOS and Linux tray wordmark is optically centered.** Choose the standalone O mark in Desktop settings for a quieter tray icon; Windows keeps its coloured app icon.

### Fixed

- **Space plays and pauses after a click.** Clicking a control left it with the
  keyboard focus, and a focused control took Space as a click of its own, so
  after clicking a track, a tab or a button, Space pressed that control again
  instead of the player. Space now plays and pauses throughout the app shell,
  including on a focused switch; text fields keep it for typing. Dialogs keep
  their own Space behavior. Enter still activates a focused control.

## [0.4.8] - 2026-10-23

### Changed

- **Cached tracks with no saved length start sooner.** Meiro reads the duration from the audio file without starting FFmpeg.
- **The macOS and Linux system trays show Meiro's wordmark. Windows keeps the coloured app icon so it stays visible in the tray and track notifications.**
- **Artwork and avatars use native rounded corners.** Their shape stays consistent as the image scales, and the cache no longer keeps separate copies for different corner radii.
- **Expanded navigation follows the Material 3 rail layout.** The selected row fills the available rail width; inactive destinations stay clear.

### Fixed

- **Go to artist from the tray mini player opens the main window on that artist's page.**
- **The Windows tray and track notifications show Meiro's coloured app icon instead of a blank white square.**
- **Search inputs keep their contents in place when focused.** Clicking the global, Settings and playlist search fields no longer causes them to jiggle.
- **Episode results play from search.** YouTube Music episode cards now use the video ID embedded in their episode-page link, so the card has a working Play action.
- **Long queues keep every upcoming track after a restart.** The saved queue no longer drops songs beyond the first 200, so the Up next list and its remaining count stay complete.

## [0.4.7] - 2026-10-22

### Added

- **A volume slider in the tray mini player.** Adjust or mute playback volume directly from the tray flyout.
- **Search Settings.** A playlist-style search button filters settings in place, including the Discord Rich Presence option.

### Changed

- **Equaliser changes apply live while music keeps playing.** Moving a band or choosing a preset no longer restarts the stream.

### Fixed

- **The player's side panel does not crowd controls in short windows.** When the window is wide but short, the queue and lyrics panel stays as an overlay behind its toggle instead of splitting side-by-side and squeezing the album artwork.
- **Palette options have a uniform size, and hover outlines no longer shift their contents.** Colour swatches also keep their contents in place when hovered.

## [0.4.6] - 2026-10-22

### Fixed

- **Discord Rich Presence finds custom clients installed with Flatpak or Snap.** On Linux, Meiro checks each client's exported socket location instead of only the official Discord Flatpak paths. Any client that exposes Discord's standard RPC socket can share activity.
- **Keyboard navigation keeps focus on the control you choose.** Tab and Shift+Tab reach row and card menus without losing focus. Menus support arrow keys, Home, End and Escape, and return focus when closed. Shift+F10 opens an item's menu, the player tabs support arrow keys, and Enter plays the selected queue track.
- **Keyboard focus follows each control's shape.** Song rows have one outline instead of an inset outline inside a second highlight. Buttons, navigation and sliders indicate the focused shape rather than their larger pointer target, and selected queue text stays readable.
- **Keyboard slider changes take effect.** Position changes seek playback, volume changes are saved, and the narrow player's volume popup keeps focus when you Tab into it.

## [0.4.5] - 2026-10-22

### Added

- **Media buttons on the Windows taskbar thumbnail.** Hover over Meiro in the taskbar for Previous, Play or Pause, and Next, the way Spotify offers them, without bringing the window back. They follow the taskbar's light or dark theme and come back after Explorer restarts.

### Fixed

- **The tab of the page already showing puts the player away.** With the player
  open, the page's own tab in the rail did nothing, so the only way back to the
  page was the player's close button. The tab now closes the player and leaves
  the page as it was.
- **The queue's Recommended heading has equal space above and below, and cannot be selected.** It lines up with the artwork and separates recommendations from chosen tracks without a full-width divider.

### Changed

- **Carousel scrollbars sit below each card's text.** A clear gap separates
  the bar from the song title and artist.
- **The player always shows the wavy progress bar.** The setting is gone, and the wave is on by default on every platform.

## [0.4.4] - 2026-10-21

### Changed

- **Queue tracks can be selected and edited together.** Use Cmd-click on macOS or Ctrl-click on Windows/Linux to select tracks, then drag any selected row to move the group or right-click for **Remove N tracks**. The selection highlight follows the active theme, and the track playing is never removed.
- **The tray keeps its place.** macOS remembers where Meiro's icon was placed in the menu bar, and Windows remembers whether it was shown on the taskbar or in its overflow.
- **The mini player uses the system's popover material where supported.** Its contents stay legible over the native backdrop, while platforms without vibrancy keep Meiro's themed surface.
- **Full builds include FFmpeg 9.0.2 for audio decoding.**
- **Scrollbars match the active theme.** Their slimmer, primary-colour thumb is consistent across pages, and carousel shelves leave more room below the bar before the next section.
- **The queue's header reads in one line.** Where the queue plays from is one line, **Playing from** and the playlist in the same size with the playlist in bold, instead of a caption over a second line. The source, **Auto-play** and the count of the songs next sit one gap apart, and closer than before.
- **A queue row is its song and nothing else.** The three-dot button and the X are gone from the rows, and the length takes the width they held. Right-click a row for **Move up**, **Move down** and **Remove from queue**. The track playing still offers no remove.
- **Shuffle arranges the whole queue, and turning it off puts the queue back.** Turning shuffle on moves the track playing to the top and shuffles every other song behind it, the way Spotify does it, instead of arranging only the songs after the track playing and leaving the ones before it out. Turning shuffle off returns the queue to the order it held, with the track playing where it was, and the generated tracks keep their place at the end.
- **A long playlist sorts and filters without a stall.** Sorting by title, artist or length is several times faster, which also shows in each key typed into a sorted playlist's search.
- **Artwork shows sooner.** A cover appears as soon as it is downloaded, rather than after it is saved to disk.

### Fixed

- **The queue's Recommended heading aligns with the artwork below it, without a full-width divider.** The recommendations get a cleaner break from the chosen tracks.
- **Long playlists show all their songs.** Later batches stay with the playlist instead of being mistaken for recommendations.
- **Closing the player no longer flashes a blank frame before the page returns.** The page now appears as the player finishes closing, without a full-window clipping mask.
- **Buttons near the sheet's rounded corners respond where they appear.** The corner decoration no longer takes pointer events from the controls beneath it.
- **The full player's cover holds still while the window is resized.** It blinked to the placeholder and was decoded again at nearly every height the window passed through, which also pushed other covers out of memory.
- **The mini player's Clear queue ends on the queue's edge.** Its label stopped 16 px short of the lengths under it, so the narrow column read as two right edges.
- **The player's controls keep their distance from their edges.** The three-dot menu on the album art sat against the artwork's corner, and the Up next, Lyrics and Related row started further below the side panel's top than from its sides; both now keep the margin the rest of the player keeps.
- **A queue that holds the same song twice picks out only the copy playing.** Both copies were drawn as playing, with the dancing bars and the tonal row, because a row was picked out by its song rather than by its place in the queue.
- **A context menu opens again where it was closed.** The mark a menu left where the pointer pressed took the next right click on that spot for itself, so a card's or a page's menu could be opened only once until the page changed.
- **A playlist write YouTube refuses is written to the log in full**, for the add and the remove path, so a refusal that the player bar shows as a line can be read whole.
- **A track whose stream stops at its end plays the next one.** YouTube's server stops at the end of a track's data, which the app took for a stream that broke off: it found the stream again and played the last moment of the track a second time. The break now ends the track.
- **A track starts at its corrected volume.** With normalization on, the first moment of a track played at the volume the track before it had — or at the plain volume when the app started — until the correction landed a moment later. The gain is now in place before the audio starts.

## [0.4.3] - 2026-10-20

### Added

- **A playlist can be deleted from its menu.** The menu on a playlist card, and the menu on a playlist page, offers **Delete playlist**. It asks first, and names the playlist it would take, because a delete cannot be undone.
- **Podcast shows open.** A show from search opens as a page with its description and its episodes, newest first, each with its description, date and length. An episode plays like a track, with seek, the queue and the player bar. An episode you leave part-way through starts where you stopped the next time you play it, also after a restart. When you are signed in, Meiro also reads and updates YouTube Music's episode progress, so you can continue listening on another device; a local resume position takes priority.

### Changed

- **Discord shows every artist on a track.** Collaborations now list all credited artists instead of only the first.
- **Settings pages have a simpler top bar.** The music search and account menu are hidden while you are in Settings.

### Fixed

- **Auto-play skips music-video recommendations.** When YouTube recommends both a song and its video, Meiro chooses the song and leaves your queue and current track alone.
- **The "Close Meiro?" prompt respects your choice.** Pressing Escape or the close button keeps the app open. Choosing **Minimize to tray** also makes sure the tray icon appears, even if **Remember my choice** is off.

## [0.4.2] - 2026-10-20

### Added

- **Windows has a portable download.** Extract the ZIP and run Meiro without installing it.

### Changed

- **Similar songs have their own section on playlist pages.** The first five suggestions appear below the playlist under **Similar songs**. Choose **Show more** to load more. Suggestions stay separate from the playlist and its queue: playing a playlist song plays the playlist, while playing a suggestion starts the suggestions.
- **The player bar keeps its mute button in narrow windows.** Hover it to reveal a vertical volume slider without taking space from the track.
- **The Linux tray menu now offers Open Meiro and Quit.** The Linux tray does not provide the icon position needed to place the mini player, so **Open Meiro** brings back the main window instead.
- **Discord Rich Presence shows a time bar with the track's length** instead of only the elapsed time.
- **Discord's member list shows the artist you are listening to** instead of Meiro's name.

### Fixed

- **Signing in and account features work again.** YouTube rejected valid sessions because a request's authorization hash did not match its destination. The hash now matches, so sign-in, library access, likes and playlist changes work as expected.
- **Discord Rich Presence works with a Flatpak Discord.** Meiro finds the socket Flatpak exports, so the manual symlink workaround is no longer needed.
- **Button labels stay whole when they fit.** Theme, playlist and shortcut buttons no longer truncate labels that have room to display in full.
- **Linux packages install the AppIndicator runtime needed to show the tray icon.**
- **Home shelves no longer show scrollbars over their artwork.** Use the left and right arrows to move through a shelf.
- **Show more on Home now appends the next sections to the feed.**

## [0.4.1] - 2026-10-19

### Changed

- **The tray mini player stays compact and vertical.** Its tabs and auto-play controls are smaller, leaving more room to see upcoming tracks.
- **Playlist sorting makes it easier to find recently added songs.** Descending order now reverses the entire playlist, across sections. You can choose the sort direction before picking a field, and changing the field keeps the direction you selected.

### Fixed

- **Discord Rich Presence shows the credited artist.** It no longer shows the song's full subtitle, which could also include the song type, album or length.

## [0.4.0] - 2026-10-18

### Added

- **Discord Rich Presence.** When enabled in Settings, Discord shows the playing track, artist, cover and elapsed time, without repeating the title in the cover's hover text. The status clears when playback pauses or stops.

### Fixed

- **Switching YouTube brand accounts selects the right channel.** The account menu now marks only the active channel as selected.
- **Tracks play while signed in.** Plays are added to your YouTube Music history after playback starts.

## [0.3.3] - 2026-10-18

### Changed

- **Playlist sort has a separate direction button.** The sort menu now only picks what to sort by, and a button beside it reverses the order in one click.

### Fixed

- **Tracks without available audio now show a clear message.** Instead of yt-dlp's technical error, the player and skip message explain that yt-dlp may need an update. The **Learn more** button gives steps for full and minimal builds.
- **Desktop launches now record errors in the log.** Errors are saved even when Meiro is opened without a terminal, so a skipped track has a reason in the log.

## [0.3.2] - 2026-10-17

### Changed

- **The tray player always shows Up next, Lyrics and Related.** The show-or-hide button is gone, so the player keeps a consistent size instead of stretching or reopening.

### Fixed

- **The tray player's theme now follows the artwork on its own.** Its colours update with each track, even when the main window is closed.

## [0.3.1] - 2026-10-17

### Changed

- **Settings is easier to browse.** Cards are grouped under Account, Appearance and sound, System, Storage and privacy, and About and support. Loudness normalization is under Sound, and listening stats are next to listening history.

### Fixed

- **Auto-play no longer queues the same song twice.** Recommendations with the same title and artist are skipped, even when their lengths are missing or the title differs only in case or punctuation. When a song is recommended as both a video and a music version, the music version is queued.

- **The tray player updates its theme with the artwork.** With dynamic colours on, it now matches each track without needing you to open the main window.

- **The tray player no longer stretches when you show or hide up next.** The player now opens again at the new size, so its content stays sharp.

- **You can reopen Meiro after closing it to the tray.** Choose **Open Meiro** in the mini player, launch the app again, click a notification or click its Dock icon to show the window.

## [0.3.0] - 2026-10-16

### Added

- **Firefox and Zen sign in with a browser window.** Account setup now opens a separate Firefox or Zen window with a temporary profile when one of those is the default browser, or when it is the one installed. Native, Flatpak and Snap installs all work, because the profile is created in the data directory the browser's sandbox sees. Meiro reads the session from that profile the way an import does, closes the window, and deletes the profile.
- **Synced lyrics.** The Lyrics tab now shows timed lyrics, from YouTube Music when it has them and from LRCLIB otherwise. The line being sung is lit and glides to the middle as the song plays, lines fade the further they are from it, and a click on a line jumps to it. Choose **Synced** or **Static** above the lyrics, where the source of the lyrics also shows; Meiro remembers the choice. A lookup that fails is tried again the next time the tab opens.
- **Windows downloads are available (untested).** Releases include an `amd64` installer in full and minimal builds. Windows support has not yet been tested.

### Fixed

- **A Firefox or Zen sign-in finds the session it just made.** Firefox keeps a fresh cookie in a write-ahead log, and the sign-in read only the main database, so a finished sign-in could look signed out. The window now makes Firefox checkpoint the cookie at once.
- **A Firefox or Zen sign-in falls back to a Chromium browser without yt-dlp.** Reading a Firefox profile needs yt-dlp. Without it, the window opens in a Chromium-based browser instead of failing.
- **A removed Flatpak or Snap install no longer hides a native browser.** An export or snap link can outlive an uninstall and win over the browser actually installed. The sign-in now asks the package manager whether the install is still there.
- **The fallback order is the same on every platform.** When the default browser is not one Meiro drives, the window opens in the first Chromium-based browser Meiro knows, on Windows and macOS too. A user Flatpak install under a custom `XDG_DATA_HOME` is found as well.
- **A Zen Flatpak install shows its session in the import menu.** The menu searched a directory Zen never writes, so a session in a Flatpak Zen was missing from the list. It now finds the profiles in the directory Flatpak persists, `~/.var/app/app.zen_browser.zen/.zen`.
- **The menu button no longer slides.** When the side menu opens or closes, the button stays above the icons instead of drifting while the menu grows.
- **Small buttons are easier to hit.** Icon buttons, chips, switches and sliders now react to a press up to 48 pixels around them, as large as their look is small. Neighbouring buttons (the player's, the queue's and a shelf's arrows) sit a little further apart, so a press on one never lands on the next. The search bar keeps one width on every page, the playlist page lines its "Songs" heading up with the other pages, and the equaliser sliders spread across their card.
- **Cards line up with their heading, and the player bar fits narrow windows.** The name and details under a card's picture start at the picture's edge, as the section heading does. In a narrow window the player bar keeps room for the track's name instead of showing "…".
- **Album, playlist and artist pages fit narrow windows.** The picture and the buttons shrink, so Play, Shuffle and the rest stay on one line. The pictures of the songs now start where the page's picture and headings do.
- **The expanded navigation rail lines up.** Its menu button sits over the icons below it and no longer pushes them down when the rail opens. The twelve colours in Settings fit on one line.
- **The menu button on a picture can be seen.** On the large picture of the player and on cards, the three dots sat straight on the artwork and vanished against a bright cover. They now have a soft round ground.
- **Song lengths no longer jump.** A song's length stayed put only until the pointer reached its row, when the menu button pushed it to the left. The button now has its place held, and the dots of the song that is paused sit in the middle of its row.
- **Window buttons on Windows sit on the grey frame.** The page surface now starts below them instead of running under them, and the navigation rail no longer keeps an empty band at its top.
- **Songs in the queue no longer show as videos.** The recommended tracks after a song now show as songs. Only real music videos carry the video badge.
- **The playlist search bar grows and shrinks with its control.** It now expands beside the buttons that play the page, and closes back into the button that opened it. It used to open in a row of its own above them, at full size, and then jump straight into the button when it closed.
- **The playlist sort menu closes when its control is pressed again.** The button that opened the menu now closes it too, as the account menu's button does.

## [0.2.0] - 2026-10-15

### Added

- **Sign in with a browser window.** Account setup opens a separate Chromium-based browser (your default browser when it is one, such as Chrome, Edge, Brave, Helium, Chromium or Vivaldi) with a temporary profile. Sign in there; Meiro reads the session, closes the window and deletes the profile. YouTube does not rotate the session because the window is not used again. Browser import and Cookie-header sign-in are under **Advanced**.
- **Ten-band equaliser.** Shape the sound in Settings → Sound with ten frequency sliders and a set of presets. Changing the equaliser restarts playback at its current position. Boosted bands reserve matching headroom to prevent clipping.
- **Loudness normalization** keeps tracks at a more consistent volume when enabled in Settings and the account is signed in.
- **Playlist sorting**: order playlist songs by title, artist, or duration in either direction. The selected order also controls Play, Shuffle, track activation, and playlist search results.
- **Last.fm scrobbling.** Connect your account in Settings; Meiro then sends what is playing and scrobbles each track once you have listened to half of it, or four minutes. Pause scrobbling without disconnecting, and plays that could not be sent are kept and retried, also after a restart.

### Changed

- A song played on its own now starts its mix directly, which saves one request.
- Settings scrolls faster, because only the cards in view are built and painted, and the hue slider paints fewer gradients. A page restored from the page cache returns to its previous scroll position.

### Fixed

- Signed-in playback is now reported to YouTube Music, so plays reach the listening history that recommendations use.
- On macOS, apps started from the Dock or Finder now find `ffmpeg` and `yt-dlp` in common tool folders such as Homebrew's.

## [0.1.0] - 2026-10-14

The first release.

### Added

- **Browse** YouTube Music: the Home feed and Explore, plus artist, album, and playlist pages, with your Library when you are signed in.
- **Search** from the bar on every page, filter the results by the categories YouTube Music offers, and keep your eight most recent searches.
- **Playback** from feeds, search results, and playlists, with seek, volume, previous and next track, shuffle, and repeat for the current track or the queue. A compact player stays available while you browse, and the full player shows the queue, lyrics, and related tracks.
- **Auto-play**, on by default, to add YouTube Music recommendations after the current queue ends, toggled from the queue.
- **Appearance** that follows the system theme or uses light or dark, with Material 3 palettes whose hue you can adjust or set from the current track's artwork.
- **Audio cache** for the ten most recently played tracks by default, with a configurable limit and folder and kept in a private cache folder. Set the limit to `0` to turn the cache off.
- **Keyboard shortcuts** for playback, navigation, search, and Settings, with a held modifier showing each button's key, all rebindable in Settings.
- **System media controls** through macOS Now Playing and Linux MPRIS, with track details, cover art, and playback state, and commands for play, pause, stop, previous, next, seek, volume, shuffle, and repeat.
- **Account import** from the YouTube Music session in Chrome, Safari, Firefox, Brave, Edge, or Helium, stored in the system credential store where one is available. Public browsing and playback need no account.
- **Search menus**: right-click a result on the search page, or an item in the panel under the search bar, to open its menu. A song offers Play next, Add to queue, Add to playlist and Copy link; an album, artist or playlist offers the page it names and its link, with Shuffle play for a playlist. The leading result offers the same menu, from a button on its artwork.
- **Playlist search**: an icon button beside a playlist page's Play and Shuffle buttons opens a bar that narrows the page to the songs whose title or artist holds what is typed. Play, Shuffle and a song's own place still use the whole playlist, so a match plays from where it sits in it.
- **Tray mini player**: the tray icon's menu opens a small player with the current track's artwork, a position slider, shuffle, previous, play or pause, next and repeat, and buttons to open Meiro or quit. On Linux it opens in the middle of the screen, since tray icons there report no clicks.
- **Packages** for macOS as one universal download that runs on Apple Silicon and Intel, and Linux `amd64` and `arm64` as `.deb`, `.rpm`, `.AppImage`, and `.tar.gz`. Full builds bundle ffmpeg and yt-dlp; minimal builds use the ones on your system.
- **Automatic updates**: the app checks once a day for a signed release, shows its notes, and offers to install, skip, or remind you later, with optional background installation in Settings. Package installs and development builds do not check.
