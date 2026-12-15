# Third-party software

The full release of Meiro ships three programs next to the app. The minimal
release does not bundle these programs; it uses the system's ffmpeg, yt-dlp,
and Node.js.

## ffmpeg

Decodes the audio. This is [FFmpeg](https://ffmpeg.org) built from source
with only the parts Meiro needs (`scripts/build-ffmpeg.sh` has the exact
configuration), licensed under the GNU Lesser General Public License version 3
(the text is in `licenses/ffmpeg-COPYING.LGPLv3`). It links OpenSSL on Linux,
under the Apache License 2.0, and uses the system's Secure Transport on macOS.
The source of the version shipped is at
<https://ffmpeg.org/releases/>. FFmpeg is a trademark of Fabrice Bellard.

## yt-dlp

Finds a stream to play and reads your browser's YouTube session. This is the
standalone build from <https://github.com/yt-dlp/yt-dlp>, released into the
public domain under the Unlicense. It bundles other free software; its
repository lists it.

## QuickJS

Runs the JavaScript that yt-dlp and Meiro need to solve YouTube's challenges. This is
the QuickJS engine from <https://github.com/quickjs-ng/quickjs>, licensed under
the MIT License (the text is in `licenses/quickjs-MIT.txt`).

## Software built into Meiro

### yt-dlp challenge solver

Meiro embeds the challenge solver scripts of
[yt-dlp-ejs](https://github.com/yt-dlp/ejs) 0.8.0, released into the public
domain under the Unlicense. They bundle
[meriyah](https://github.com/meriyah/meriyah) under the ISC License and
[astring](https://github.com/davidbonnet/astring) under the MIT License; the
header of `internal/playerjs/ejs/lib.min.js` carries both notices.

### goja

Meiro runs the solver's output in [goja](https://github.com/dop251/goja), a
JavaScript engine written in Go, licensed under the MIT License.
