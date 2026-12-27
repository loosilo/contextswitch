#!/bin/sh
# Join the frames frames.mjs drew into a GIF and an MP4, each shown for as long as frames.json says.
# Needs ffmpeg and python3.
#
#   e2e/demo/gif.sh DIR OUT.gif [OUT.mp4]
set -eu
[ $# -ge 2 ] || { echo "usage: e2e/demo/gif.sh DIR OUT.gif [OUT.mp4]" >&2; exit 2; }
python3 - "$1" <<'PY'
import json, pathlib, sys
d = pathlib.Path(sys.argv[1]).resolve()
frames = json.loads((d / "frames.json").read_text())["frames"]
lines = [f"file '{d}/{i:03}.png'\nduration {f['seconds']}" for i, f in enumerate(frames)]
lines.append(f"file '{d}/{len(frames) - 1:03}.png'")  # ffmpeg drops the last duration otherwise
(d / "list.txt").write_text("\n".join(lines) + "\n")
PY
ffmpeg -loglevel error -y -f concat -safe 0 -i "$1/list.txt" \
	-vf 'split[a][b];[a]palettegen=max_colors=128[p];[b][p]paletteuse=dither=none' -fps_mode vfr -loop 0 "$2"
if [ $# -ge 3 ]; then
	ffmpeg -loglevel error -y -f concat -safe 0 -i "$1/list.txt" \
		-vf 'fps=10,pad=ceil(iw/2)*2:ceil(ih/2)*2,format=yuv420p' -movflags +faststart "$3"
fi
