#!/usr/bin/env bash
# Generate local test fixtures. These are intentionally not committed.
set -euo pipefail
mkdir -p testdata

ffmpeg -y -v error -f lavfi -i testsrc2=size=1280x720:rate=30 \
  -f lavfi -i sine=frequency=440:sample_rate=48000 \
  -t 6 -c:v libx264 -pix_fmt yuv420p -c:a aac -shortest \
  testdata/sample.mp4

ffmpeg -y -v error -f lavfi -i sine=frequency=440:sample_rate=44100 \
  -t 8 -c:a libmp3lame -b:a 192k testdata/sample.mp3

ffmpeg -y -v error -f lavfi -i testsrc2=size=640x360:rate=30 \
  -t 4 -c:v libx264 -pix_fmt yuv420p testdata/sample-video.mp4

ffmpeg -y -v error -f lavfi -i sine=frequency=440:sample_rate=44100 \
  -t 4 -c:a flac testdata/sample.flac

head -c 1024 /dev/urandom > testdata/corrupt.bin

echo "Fixtures written to testdata/"
