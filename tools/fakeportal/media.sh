#!/bin/sh
# media.sh DIR: a small HLS film with two qualities and two sound tracks for
# the fake library (needs ffmpeg).
set -eu
dir=${1:?usage: media.sh DIR}
mkdir -p "$dir"
cd "$dir"
hls() { ffmpeg -nostdin -loglevel error -y "$@" -f hls -hls_time 4 -hls_playlist_type vod; }
video="-f lavfi -i testsrc2=duration=60:size=854x480:rate=24"
hls $video -an -c:v libx264 -preset ultrafast -pix_fmt yuv420p -g 96 -vf scale=854:480 -hls_segment_filename v480-%d.ts v480.m3u8
hls $video -an -c:v libx264 -preset ultrafast -pix_fmt yuv420p -g 96 -vf scale=1280:720 -hls_segment_filename v720-%d.ts v720.m3u8
hls -f lavfi -i sine=frequency=300:duration=60 -c:a aac -hls_segment_filename a1-%d.ts a1.m3u8
hls -f lavfi -i sine=frequency=500:duration=60 -c:a aac -hls_segment_filename a2-%d.ts a2.m3u8
cat >master.m3u8 <<'M'
#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="Русский",LANGUAGE="ru",AUTOSELECT=YES,DEFAULT=YES,URI="a1.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="Английский",LANGUAGE="en",AUTOSELECT=NO,DEFAULT=NO,URI="a2.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=854x480,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="audio0"
v480.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2400000,RESOLUTION=1280x720,CODECS="avc1.4d401f,mp4a.40.2",AUDIO="audio0"
v720.m3u8
M
