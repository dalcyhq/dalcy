#!/bin/bash
# Fetch the media of edit.dalcy.yaml: a green-screen shot keyed over a shot of the soldier on the balcony.
#
# Both shots are from Tears of Steel, (c) Blender Foundation, mango.blender.org, CC BY 3.0. The green-screen shot is
# the live-action plate 08_3a from the film's original footage (media.xiph.org/tearsofsteel/tearsofsteel-footage-exr),
# scaled to 1280x720 and written as BT.709 limited-range video; the balcony is a shot of the 1080p film.
#
# The plate is 72 OpenEXR frames of about 7 MB each. The files are written to media/ next to this script and are not committed.
set -eu
cd "$(dirname "$0")"
PLATE=https://media.xiph.org/tearsofsteel/tearsofsteel-footage-exr/08_3a/linear_hd
FILM=https://media.xiph.org/tearsofsteel/tears_of_steel_1080p.webm
FFMPEG=${DALCY_FFMPEG:-ffmpeg}
mkdir -p media
frames=$(mktemp -d)
trap 'rm -rf "$frames"' EXIT

seq -f "08_3a_%05g.exr" 0 71 | xargs -P4 -I{} curl -fsS -o "$frames/{}" "$PLATE/{}"
"$FFMPEG" -hide_banner -loglevel error -y -framerate 24 -i "$frames/08_3a_%05d.exr" \
  -vf "format=gbrpf32le,zscale=tin=linear:t=bt709:m=bt709:r=tv:w=1280:h=720,format=yuv420p" \
  -c:v libx264 -preset slow -crf 16 -g 24 -pix_fmt yuv420p -colorspace bt709 -color_primaries bt709 -color_trc bt709 \
  -color_range tv media/actor.mp4

# The balcony shot, 3 s, cropped to 1280x720 at 24 fps.
"$FFMPEG" -hide_banner -loglevel error -y -ss 98.25 -i "$FILM" -t 3 -vf "fps=24,scale=-2:720,crop=1280:720" -an \
  -c:v libx264 -preset slow -crf 16 -g 24 -pix_fmt yuv420p media/balcony.mp4
