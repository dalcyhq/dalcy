#!/bin/bash
# Cut the three demo shots for edit.dalcy.yaml from the Tears of Steel 1080p film.
#
# Tears of Steel, (c) Blender Foundation, mango.blender.org, CC BY 3.0.
#
# ffmpeg seeks over HTTP, so only the byte ranges around each shot are downloaded (a few MB each).
# The clips are written to media/ next to this script and are not committed.
set -eu
cd "$(dirname "$0")"
FILM=https://media.xiph.org/tearsofsteel/tears_of_steel_1080p.webm
FFMPEG=${DALCY_FFMPEG:-ffmpeg}
mkdir -p media

# name, start in the film (s), frames at 24 fps
shot() {
  "$FFMPEG" -hide_banner -loglevel error -y -ss "$2" -i "$FILM" -frames:v "$3" -t "$(echo "scale=6; $3/24" | bc)" \
    -c:v libx264 -preset slow -crf 16 -pix_fmt yuv420p -g 24 \
    -c:a aac -b:a 192k -ar 48000 -ac 2 "media/$1.mp4"
}

shot ship 98.25 99   # spaceship through the porthole, one shot
shot celia 358 98    # Thom and Celia, shallow focus, up to the next cut
shot thom 268 144    # Thom walks along the canal
