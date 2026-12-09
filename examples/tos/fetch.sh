#!/bin/bash
# Fetch the media of edit.dalcy.yaml: three shots cut from the Tears of Steel 1080p film, music, a logo
# and a title.
#
# Tears of Steel, (c) Blender Foundation, mango.blender.org, CC BY 3.0.
# "Local Forecast - Elevator", Kevin MacLeod (incompetech.com), CC BY 4.0.
#
# ffmpeg seeks over HTTP, so only the byte ranges around each shot are downloaded (a few MB each).
# The files are written to media/ next to this script and are not committed.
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

curl -fsS -o media/music.mp3 "https://incompetech.com/music/royalty-free/mp3-royaltyfree/Local%20Forecast%20-%20Elevator.mp3"

# The logo is a full-frame transparent picture, so it sits in its corner without being positioned.
"$FFMPEG" -hide_banner -loglevel error -y -f lavfi -i "color=c=black@0:s=1920x1080:d=1,format=rgba,\
drawbox=x=1600:y=60:w=260:h=100:c=black@0.55:t=fill:replace=1,\
drawtext=text=dalcy:fontcolor=white:fontsize=72:x=1730-tw/2:y=110-th/2" -frames:v 1 media/logo.png

"$FFMPEG" -hide_banner -loglevel error -y -f lavfi -i "color=c=black@0:s=1920x1080:d=1,format=rgba,\
drawtext=text='TEARS OF STEEL':fontcolor=white:fontsize=110:borderw=3:bordercolor=black@0.6:x=(w-tw)/2:y=760" \
  -frames:v 1 media/title.png
