"""Draws an asciinema recording as an animated SVG terminal window, for the README.

pyte plays the recording as a terminal would (colors and dim included); each moment the screen changed
becomes a frame, and one CSS animation steps through them. Text runs are placed at their own column and
broken at spaces, so columns stay aligned in whichever monospace font the viewer has.

    python3 -m pip install pyte==0.8.2
    python3 e2e/demo/cast2svg.py /tmp/demo.cast assets/demo.svg
"""

import html
import json
import sys

import pyte

HOLD = 7.0  # seconds the last screen stays before the loop starts again
LEAD = 0.6  # seconds of the first screen
FONT = 14
CW = FONT * 0.6  # column width
LH = 20  # line height
PAD = 20
BAR = 34  # title bar

BG = "#0d1117"
FG = "#e6edf3"
DIM = "#7d8590"
COLORS = {
    "black": "#484f58", "red": "#ff7b72", "green": "#3fb950", "brown": "#d29922",
    "blue": "#58a6ff", "magenta": "#bc8cff", "cyan": "#39c5cf", "white": "#b1bac4",
    "brightblack": "#6e7681", "brightred": "#ffa198", "brightgreen": "#56d364",
    "brightyellow": "#e3b341", "brightblue": "#79c0ff", "brightmagenta": "#d2a8ff",
    "brightcyan": "#56d4dd", "brightwhite": "#ffffff",
}


class DimScreen(pyte.Screen):
    """pyte drops SGR 2 (dim); keep it, as the tool's right-hand column uses it."""

    def select_graphic_rendition(self, *attrs, **kwargs):
        dim = None
        if 2 in attrs:
            dim = True
        elif not attrs or 0 in attrs or 22 in attrs:
            dim = False
        super().select_graphic_rendition(*attrs, **kwargs)
        if dim is not None:
            self.dim = dim
        self.cursor.attrs = self.cursor.attrs._replace(blink=getattr(self, "dim", False))


def color(ch):
    if ch.blink:  # dim, see DimScreen
        return DIM
    if ch.fg in COLORS:
        return COLORS[ch.fg]
    if ch.fg != "default" and len(ch.fg) == 6:
        return "#" + ch.fg
    return FG


def runs(line, cols):
    """(column, color, bold, text) for each run of same-styled text, split at spaces."""
    out, start, cur = [], None, None
    for x in range(cols + 1):
        ch = line[x] if x < cols else None
        key = None if ch is None or ch.data == " " else (color(ch), ch.bold)
        if key != cur:
            if cur is not None:
                out.append((start, cur[0], cur[1], "".join(line[i].data for i in range(start, x))))
            start, cur = x, key
    return out


def main(cast, out):
    with open(cast, encoding="utf-8") as f:
        header = json.loads(f.readline())
        events = [json.loads(l) for l in f if l.strip()]
    cols, rows = header["width"], header["height"]
    screen = DimScreen(cols, rows)
    stream = pyte.Stream(screen)

    frames = []  # (time, rows as tuples of runs, cursor or None)
    t0 = events[0][0] - LEAD
    for i, (t, kind, data) in enumerate(events):
        if kind != "o":
            continue
        stream.feed(data)
        if i + 1 < len(events) and events[i + 1][0] - t < 0.02:
            continue  # one write split in pieces: draw it once
        lines = tuple(tuple(runs(screen.buffer[y], cols)) for y in range(rows))
        cursor = None if screen.cursor.hidden else (screen.cursor.x, screen.cursor.y)
        frames.append((t - t0, lines, cursor))
    frames.insert(0, (0.0, frames[0][1], frames[0][2]))
    total = frames[-1][0] + HOLD

    # Each different line is drawn once and placed in frames with <use>.
    ids = {}
    defs = []
    for _, lines, _ in frames:
        for line in lines:
            if line and line not in ids:
                ids[line] = "l%d" % len(ids)
                parts = []
                for x, c, bold, text in line:
                    weight = ' font-weight="bold"' if bold else ""
                    parts.append('<text x="%.1f" style="fill:%s"%s>%s</text>'
                                 % (x * CW, c, weight, html.escape(text)))
                defs.append('<g id="%s">%s</g>' % (ids[line], "".join(parts)))

    w = round(cols * CW + 2 * PAD)
    h = round(rows * LH + 2 * PAD + BAR)
    sw, sh = w, rows * LH
    strip, keys = [], []
    for n, (t, lines, cursor) in enumerate(frames):
        body = []
        for y, line in enumerate(lines):
            if line:
                body.append('<use href="#%s" y="%d"/>' % (ids[line], y * LH + 15))
        if cursor:
            cx, cy = cursor
            body.append('<rect x="%.1f" y="%d" width="%.1f" height="%d" style="fill:%s;fill-opacity:.75"/>'
                        % (cx * CW, cy * LH + 2, CW, LH - 2, FG))
        strip.append('<g transform="translate(0 %d)">%s</g>' % (n * sh, "".join(body)))
        keys.append("%.3f%%{transform:translateY(-%dpx)}" % (100 * t / total, n * sh))

    svg = f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" role="img" aria-label="coswitch use acme-dev, then coswitch set namespace=payments, in a terminal">
<style>
.strip{{animation:play {total:.2f}s steps(1,end) infinite}}
@keyframes play{{{"".join(keys)}}}
text{{white-space:pre}}
</style>
<defs>{"".join(defs)}<clipPath id="screen"><rect width="{sw}" height="{sh}"/></clipPath></defs>
<rect x=".5" y=".5" width="{w - 1}" height="{h - 1}" rx="10" style="fill:{BG};stroke:#30363d"/>
<circle cx="22" cy="18" r="6" style="fill:#ff5f57"/><circle cx="42" cy="18" r="6" style="fill:#febc2e"/><circle cx="62" cy="18" r="6" style="fill:#28c840"/>
<text x="{w / 2}" y="22" text-anchor="middle" style="fill:{DIM};font:12px -apple-system,BlinkMacSystemFont,'Segoe UI',Helvetica,Arial,sans-serif">zsh</text>
<g transform="translate({PAD} {PAD + BAR})" clip-path="url(#screen)" font-family="ui-monospace,SFMono-Regular,'SF Mono',Menlo,Consolas,'Liberation Mono',monospace" font-size="{FONT}">
<g class="strip">{"".join(strip)}</g>
</g>
</svg>
"""
    with open(out, "w", encoding="utf-8") as f:
        f.write(svg)
    print("%s: %d frames, %.1fs, %d bytes" % (out, len(frames), total, len(svg.encode())))


if __name__ == "__main__":
    main(*sys.argv[1:])
