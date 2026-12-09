#!/bin/bash
# Fetch the media of edit.dalcy.yaml: one minute of a spoken Japanese Wikipedia article.
#
# 日本語版ウィキペディア 録音記事「女神湖」2026年1月2日11時52分, by 麦茶亭しげちー, CC BY-SA 4.0,
# https://commons.wikimedia.org/wiki/File:日本語版ウィキペディア_録音記事「女神湖」2026年1月2日11時52分.ogg
# The minute from 0:10 is cut out and written as 16 kHz mono WAV; nothing else is changed.
#
# The file is written to media/ next to this script and is not committed.
set -eu
cd "$(dirname "$0")"
URL='https://upload.wikimedia.org/wikipedia/commons/a/a3/%E6%97%A5%E6%9C%AC%E8%AA%9E%E7%89%88%E3%82%A6%E3%82%A3%E3%82%AD%E3%83%9A%E3%83%87%E3%82%A3%E3%82%A2_%E9%8C%B2%E9%9F%B3%E8%A8%98%E4%BA%8B%E3%80%8C%E5%A5%B3%E7%A5%9E%E6%B9%96%E3%80%8D2026%E5%B9%B41%E6%9C%882%E6%97%A511%E6%99%8252%E5%88%86.ogg'
FFMPEG=${DALCY_FFMPEG:-ffmpeg}
mkdir -p media
"$FFMPEG" -hide_banner -loglevel error -y -ss 10 -i "$URL" -t 60 -ar 16000 -ac 1 media/ja.wav
