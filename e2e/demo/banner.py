"""Draw the README's banner, for GitHub's dark and light pages, wide and phone: every lane moves with the name.

    python3 e2e/demo/banner.py     # writes assets/banner-{dark,light}.svg and assets/banner-phone-{dark,light}.svg
"""

from pathlib import Path

ONE, TWO = "bakery", "river"
LINE = ["Change projects without carrying", "the last one's settings along."]
LANES = [
    ("folder", "~/bakery", "~/river"),
    ("API_URL", "stage.bakery.example", "river-gauges.example"),
    ("DB_PASSWORD", "••••••", ""),
    ("DATA", "", "~/river/counts"),
    ("git", "hello@ada.example", "ada@university.example"),
    ("node", "22", ""),
    ("python", "", "3.13"),
]
THEMES = {
    "dark": dict(ink="#f0f3f6", soft="#9aa4af", track="#39424d", dot="#00d7ff", card="#12171d", edge="#262e37"),
    "light": dict(ink="#101418", soft="#59636e", track="#c9d1d9", dot="#0086a8", card="#f6f8fa", edge="#d8dee4"),
}
SANS = "-apple-system, BlinkMacSystemFont, 'Segoe UI', 'Noto Sans', Helvetica, Arial, sans-serif"
MONO = "ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, 'Liberation Mono', monospace"
# Where things stand: the page, the mark and the words beside it, the card, and the three columns inside it.
WIDE = dict(
    size=(1200, 400), mark="translate(0 0)", name=(40, 226, 58), line=(42, 270, 25),
    card=(548, 32, 612, 336), text=17, first=76, row=36, columns=(580, 742, 834), travel=60,
)
PHONE = dict(
    size=(400, 428), mark="translate(-24 -76) scale(.8)", name=(12, 104, 40), line=(13, 134, 18.5),
    card=(4, 182, 392, 242), text=13.5, first=210, row=27, columns=(18, 138, 194), travel=36,
)


def draw(c, at):
    (width, height), (x, y, w, h) = at["size"], at["card"]
    label, lane, value = at["columns"]
    first, row, travel = at["first"], at["row"], at["travel"]
    typed = label + at["text"] * 0.602 * len("$ coswitch use ")
    out = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {width} {height}" role="img" '
        f'aria-label="contextswitch: {" ".join(LINE).rstrip(".")}">',
        "<style>",
        f"text {{ font-family: {MONO}; font-size: {at['text']}px; fill: {c['ink']} }}",
        f".soft {{ fill: {c['soft']} }}",
        # One round: rest on the first name, move lane by lane, rest on the second, move back.
        f"@keyframes move {{ 0%, 30% {{ transform: translateX(0) }} 36%, 86% {{ transform: translateX({travel}px) }}"
        " 92%, 100% { transform: translateX(0) } }",
        "@keyframes one { 0%, 31% { opacity: 1 } 34%, 88% { opacity: 0 } 91%, 100% { opacity: 1 } }",
        "@keyframes two { 0%, 31% { opacity: 0 } 34%, 88% { opacity: 1 } 91%, 100% { opacity: 0 } }",
        ".dot { animation: move 9s cubic-bezier(.6, 0, .2, 1) infinite }",
        ".one { animation: one 9s linear infinite } .two { animation: two 9s linear infinite }",
        f"@media (prefers-reduced-motion: reduce) {{ .dot {{ animation: none; transform: translateX({travel}px) }}"
        " .one { animation: none; opacity: 0 } .two { animation: none; opacity: 1 } }",
        "</style>",
        # The mark: two lanes, and the dot on the one in use.
        f'<g transform="{at["mark"]}">',
        f'<g stroke="{c["track"]}" stroke-width="9" stroke-linecap="round"><path d="M44 128h52M100 160h52"/></g>',
        f'<circle cx="126" cy="128" r="12" fill="{c["dot"]}"/></g>',
        '<text x="{}" y="{}" style="font: 700 {}px {}; letter-spacing: -.028em">contextswitch</text>'.format(*at["name"], SANS),
        *(
            f'<text x="{at["line"][0]}" y="{at["line"][1] + i * at["line"][2] * 1.3:.0f}" class="soft" '
            f'style="font: 400 {at["line"][2]}px {SANS}">{words}</text>'
            for i, words in enumerate(LINE)
        ),
        f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="14" fill="{c["card"]}" stroke="{c["edge"]}"/>',
        f'<text x="{label}" y="{first}"><tspan class="soft">$ </tspan>coswitch use</text>',
        f'<text x="{typed:.0f}" y="{first}" class="one" font-weight="700">{ONE}</text>',
        f'<text x="{typed:.0f}" y="{first}" class="two" font-weight="700" opacity="0">{TWO}</text>',
    ]
    for i, (name, one, two) in enumerate(LANES):
        y = first + row * (i + 1) + row * 0.1
        base = y + at["text"] * 0.35
        delay = f"animation-delay: {i * 0.09:.2f}s"
        out += [
            f'<text x="{label}" y="{base:.1f}" class="soft">{name}</text>',
            f'<path d="M{lane} {y:.1f}h{travel}" stroke="{c["track"]}" stroke-width="4" stroke-linecap="round"/>',
            f'<circle class="dot" cx="{lane}" cy="{y:.1f}" r="{row * 0.21:.1f}" fill="{c["dot"]}" style="{delay}"/>',
            f'<text x="{value}" y="{base:.1f}" class="one{"" if one else " soft"}" style="{delay}">{one or "not set"}</text>',
            f'<text x="{value}" y="{base:.1f}" class="two{"" if two else " soft"}" opacity="0" style="{delay}">{two or "not set"}</text>',
        ]
    return "\n".join([*out, "</svg>", ""])


assets = Path(__file__).resolve().parents[2] / "assets"
for theme, colours in THEMES.items():
    (assets / f"banner-{theme}.svg").write_text(draw(colours, WIDE))
    (assets / f"banner-phone-{theme}.svg").write_text(draw(colours, PHONE))
