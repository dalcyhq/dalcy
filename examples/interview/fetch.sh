#!/bin/bash
# Fetch the media of edit.dalcy.yaml: one minute of an interview with the physical geographer Hannah Cloke.
#
# "Interview on extreme weather with physical geographer Hannah Cloke", The Royal Society, CC BY 3.0,
# https://commons.wikimedia.org/wiki/File:Interview_on_extreme_weather_with_physical_geographer_Hannah_Cloke_%E2%80%93_The_Royal_Society.webm
# The interview is shortened and re-encoded here; nothing else is changed.
#
# ffmpeg seeks over HTTP, so only the bytes around the excerpt are downloaded.
# The file is written to media/ next to this script and is not committed.
set -eu
cd "$(dirname "$0")"
URL='https://upload.wikimedia.org/wikipedia/commons/9/99/Interview_on_extreme_weather_with_physical_geographer_Hannah_Cloke_%E2%80%93_The_Royal_Society.webm'
FFMPEG=${DALCY_FFMPEG:-ffmpeg}
mkdir -p media

# 75 s starting at 1:00 of the interview, at 24 fps and 1280x720, which is enough for a demo.
"$FFMPEG" -hide_banner -loglevel error -y -ss 60 -i "$URL" -t 75 -vf "scale=1280:720,fps=24" \
  -c:v libx264 -preset slow -crf 18 -pix_fmt yuv420p -g 24 -c:a aac -b:a 160k -ar 48000 -ac 2 media/interview.mp4
