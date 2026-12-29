#!/usr/bin/env bash
# Draws the icons of the installable app from static/favicon.svg. Needs ImageMagick 7; run it after the mark changed.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../static"
brand='#b3203a' # the fill of the mark
mkdir -p icons

mark() { magick -background none -density "$((96 * $1 / 28 + 1))" favicon.svg -resize "${1}x${1}" "${@:2}"; }
# Full bleed with the mark in the middle: phones cut their own shape out of it, at least the inner 80 % stay.
bleed() { mark "$(($1 * 4 / 5))" -background "$brand" -gravity center -extent "${1}x${1}" -alpha remove -strip "$2"; }

# The rounded square is drawn anew: ImageMagick's own SVG reader makes its corners angular.
rounded() {
    local radius=$(($1 * 6 / 28)) far=$(($1 - 1))
    magick -size "${1}x${1}" xc:none -fill "$brand" -draw "roundrectangle 0,0 $far,$far $radius,$radius" \
        \( -background none -density "$((96 * $1 / 28 + 1))" favicon.svg -resize "${1}x${1}" \) -composite -strip "PNG32:$2"
}

for size in 192 512; do
    rounded "$size" "icons/app-$size.png"
    bleed "$size" "PNG24:icons/maskable-$size.png"
done
bleed 180 PNG24:icons/apple-touch.png
