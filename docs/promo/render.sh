#!/bin/sh
# Render the hero pages to 2400x1500 PNGs and the social pages to 1280x640, the
# size GitHub recommends for a repository social preview, beside them.
cd "$(dirname "$0")" || exit 1
render() { # page width height resize
  agent-browser set viewport "$2" "$3" 2 >/dev/null
  for t in light dark; do
    agent-browser open "file://$PWD/$1-$t.html" >/dev/null && sleep 1 &&
      agent-browser screenshot "$PWD/$1-$t.png" >/dev/null &&
      magick "$PWD/$1-$t.png" -resize "$4" "$PWD/$1-$t.png"
  done
}
render hero 1600 1000 2400x
render social 1280 640 1280x640
