"""Draw the README's banner, for GitHub's dark and light pages: every lane moves when the name changes.

    python3 e2e/demo/banner.py     # writes assets/banner-dark.svg and assets/banner-light.svg
"""

from pathlib import Path

LANES = [
    ("API_URL", "localhost:4000", "staging.client-a.test"),
    ("DB_PASSWORD", "••••••", "••••••"),
    ("git", "ada@home.example", "ada@client-a.example"),
    ("node", "26", "22"),
    ("terraform", "", "staging"),
    ("your tool", "", "client-a"),
]
THEMES = {
    "dark": dict(ink="#f0f3f6", soft="#9aa4af", track="#39424d", dot="#00d7ff", card="#12171d", edge="#262e37"),
    "light": dict(ink="#101418", soft="#59636e", track="#c9d1d9", dot="#0086a8", card="#f6f8fa", edge="#d8dee4"),
}
SANS = "-apple-system, BlinkMacSystemFont, 'Segoe UI', 'Noto Sans', Helvetica, Arial, sans-serif"
MONO = "ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, 'Liberation Mono', monospace"
LEFT, RIGHT = 716, 776  # where a lane's dot rests for the first name and for the second


def draw(c):
    out = [
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1200 400" role="img" '
        'aria-label="contextswitch: one name switches the whole terminal">',
        "<style>",
        f"text {{ font-family: {MONO}; font-size: 17px; fill: {c['ink']} }}",
        f".soft {{ fill: {c['soft']} }}",
        # One round: rest on shop, move lane by lane, rest on client-a, move back.
        "@keyframes move { 0%, 30% { transform: translateX(0) } 36%, 86% { transform: translateX(60px) } 92%, 100% { transform: translateX(0) } }",
        "@keyframes one { 0%, 31% { opacity: 1 } 34%, 88% { opacity: 0 } 91%, 100% { opacity: 1 } }",
        "@keyframes two { 0%, 31% { opacity: 0 } 34%, 88% { opacity: 1 } 91%, 100% { opacity: 0 } }",
        ".dot { animation: move 9s cubic-bezier(.6, 0, .2, 1) infinite }",
        ".one { animation: one 9s linear infinite } .two { animation: two 9s linear infinite }",
        "@media (prefers-reduced-motion: reduce) { .dot { animation: none; transform: translateX(60px) }"
        " .one { animation: none; opacity: 0 } .two { animation: none; opacity: 1 } }",
        "</style>",
        # The mark: two lanes, and the dot on the one in use.
        f'<g stroke="{c["track"]}" stroke-width="9" stroke-linecap="round"><path d="M44 128h52M100 160h52"/></g>',
        f'<circle cx="126" cy="128" r="12" fill="{c["dot"]}"/>',
        f'<text x="40" y="236" style="font: 700 58px {SANS}; letter-spacing: -1.6px">contextswitch</text>',
        f'<text x="42" y="282" class="soft" style="font: 400 24px {SANS}">One name switches the whole terminal.</text>',
        f'<rect x="548" y="40" width="612" height="320" rx="14" fill="{c["card"]}" stroke="{c["edge"]}"/>',
        '<text x="580" y="86"><tspan class="soft">$ </tspan>coswitch use</text>',
        '<text x="734" y="86" class="one" font-weight="700">shop</text>',
        '<text x="734" y="86" class="two" font-weight="700" opacity="0">client-a</text>',
    ]
    for i, (name, one, two) in enumerate(LANES):
        y = 134 + i * 38
        delay = f"animation-delay: {i * 0.09:.2f}s"
        out += [
            f'<text x="580" y="{y + 6}" class="soft">{name}</text>',
            f'<path d="M{LEFT} {y}H{RIGHT}" stroke="{c["track"]}" stroke-width="4" stroke-linecap="round"/>',
            f'<circle class="dot" cx="{LEFT}" cy="{y}" r="8" fill="{c["dot"]}" style="{delay}"/>',
            f'<text x="812" y="{y + 6}" class="one{"" if one else " soft"}" style="{delay}">{one or "not set"}</text>',
            f'<text x="812" y="{y + 6}" class="two" opacity="0" style="{delay}">{two}</text>',
        ]
    return "\n".join([*out, "</svg>", ""])


assets = Path(__file__).resolve().parents[2] / "assets"
for name, colours in THEMES.items():
    (assets / f"banner-{name}.svg").write_text(draw(colours))
