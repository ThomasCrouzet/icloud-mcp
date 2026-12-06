#!/usr/bin/env python3
"""Build the README chat demo: a simulated conversation as an animated SVG.

The output is one self-contained SVG. It uses CSS keyframes only: no script,
no external font, no image. It follows the light or dark color scheme of the
viewer. The conversation is fictional. Every tool name in SCRIPT is a real
tool of the server (see docs/architecture.md, "Tool inventory").

Usage:
  python3 scripts/demo/make_chat_demo.py        # docs/assets/demo/icloud-mcp-chat-demo.svg
  python3 scripts/demo/make_chat_demo.py --scheme dark -o /tmp/dark.svg

Requirements: Python 3 standard library only. The output is deterministic.
"""
import argparse
from html import escape
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
ASSET = ROOT / "docs" / "assets" / "demo" / "icloud-mcp-chat-demo.svg"

# ---------------------------------------------------------------- scenario
# (time in seconds, kind, payload). Edit the text here, then run the script.
SCRIPT = [
    (0.6, "user", ["This week is chaos. Find me a free evening for",
                   "dinner with Maya at Luigi's, and book it."]),
    (2.3, "chips", [("search_events", 0.0, 0.7), ("find_free_slots", 0.6, 0.7)]),
    (3.9, "agent", ["Chaos confirmed: 23 events. Exactly one",
                    "evening survived. Thursday, 7:30 PM."]),
    (5.7, "chips", [("create_event", 0.0, 0.7)]),
    (6.6, "event", None),
    (8.9, "user", ["Remind me to buy flowers before."]),
    (9.9, "chips", [("create_reminder", 0.0, 0.7)]),
    (10.8, "reminder", None),
    (11.6, "agent", ["Thursday, 6 PM. No gas station bouquets."]),
    (14.0, "user", ["Email Maya the plan."]),
    (15.0, "chips", [("search_contacts", 0.0, 0.7), ("create_draft", 0.6, 0.7)]),
    (16.5, "draft", None),
    (17.4, "agent", ["Drafted, not sent. Sending needs mail.send,",
                     "and you never granted it. Your call."]),
    (21.2, "user", ["Sent it myself. And I got the flowers."]),
    (22.2, "chips", [("update_reminder", 0.0, 0.7)]),
    (23.1, "done", None),
    (24.6, "agent", ["Look at you. Thursday doesn't stand a chance."]),
]
TICK_DELAY = 0.55      # the checkbox ticks this long after the card arrives
FADE_AT = 28.2         # the conversation fades out
DURATION = 29.5        # loop length in seconds
TYPING_AFTER = 0.55    # the typing dots start this long after a user message

# ---------------------------------------------------------------- geometry
W, H = 840, 660
WIN_X, WIN_Y, WIN_W, WIN_H, WIN_R = 40, 20, 760, 580, 14
BAR_H, COMPOSER_H = 52, 60
LEFT, RIGHT = WIN_X + 22, WIN_X + WIN_W - 22
VIEW_TOP = WIN_Y + BAR_H
VIEW_BOTTOM = WIN_Y + WIN_H - COMPOSER_H
FONT, LINE_H, PAD_X, PAD_Y = 15, 20, 14, 9
MONO = 12
CHIP_H = 26
GAP, TURN_GAP = 8, 16   # between elements of one speaker, between speakers
FADE_H = 18             # the chat fades over this height below the title bar

SANS = "-apple-system,BlinkMacSystemFont,'SF Pro Text',system-ui,'Helvetica Neue',Arial,sans-serif"
MONO_FONT = "ui-monospace,'SF Mono',SFMono-Regular,Menlo,Consolas,monospace"
SPRING = "cubic-bezier(.3,1.4,.5,1)"
EASE = "cubic-bezier(.25,.8,.25,1)"

LIGHT = {
    "win": "#ffffff", "bar": "#f4f4f6", "line": "#d9d9de", "text": "#1c1c1e",
    "muted": "#6e6e73", "agent": "#e9e9eb", "user": "#007aff", "chip": "#f2f2f7",
    "card": "#ffffff", "tile": "#ffffff", "red": "#ff3b30",
    "ring": "#c7c7cc", "edge": "#000000", "edgeo": ".14", "shadow": ".10",
}
DARK = {
    "win": "#1c1c1e", "bar": "#2a2a2d", "line": "#3a3a3d", "text": "#f5f5f7",
    "muted": "#aeaeb2", "agent": "#2c2c2e", "user": "#0a84ff", "chip": "#262628",
    "card": "#2c2c2e", "tile": "#1c1c1e", "red": "#ff453a",
    "ring": "#636366", "edge": "#ffffff", "edgeo": ".16", "shadow": ".30",
}

# Advance widths of ASCII 32 to 126 in 1/1000 em, measured once on Inter
# Regular. SF Pro Text is slightly narrower, hence FIT. Each bubble line
# carries textLength, so a host with another system font adjusts the letter
# spacing by a fraction of a pixel and the text never leaves its bubble.
WIDTHS = [int(v) for v in (
    "281 288 466 633 642 982 644 300 365 365 501 662 288 460 288 360 631 407 610 618 646 593 620 566 619 620 "
    "288 302 662 662 662 511 966 690 654 730 722 601 590 746 743 269 571 672 565 903 753 765 639 765 644 642 "
    "646 744 690 985 682 679 629 365 360 365 471 456 323 562 612 571 612 583 370 613 591 242 242 549 242 876 "
    "591 600 612 612 376 528 327 591 562 818 546 562 552 426 333 426 662").split()]
FIT = 0.975
CODE = "mail.send"          # set in the monospace font inside a bubble
CODE_SIZE = FONT           # same size and baseline as the sentence


def text_width(text, size):
    return sum(WIDTHS[ord(char) - 32] for char in text) * size / 1000 * FIT


def line_width(line):
    if CODE in line:
        rest = line.replace(CODE, "")
        return text_width(rest, FONT) + len(CODE) * CODE_SIZE * 0.6
    return text_width(line, FONT)


def pct(seconds):
    return f"{max(0.0, min(seconds, DURATION)) / DURATION * 100:.2f}%"


class Builder:
    def __init__(self):
        self.css = []
        self.body = []
        self.count = 0
        self.y = VIEW_TOP + 18
        self.last_side = None
        self.scroll = []          # (time, offset)
        self.offset = 0

    # -- layout helpers
    def place(self, side, height, time):
        if self.last_side is not None:
            self.y += GAP if side == self.last_side else TURN_GAP
        top = self.y
        self.y += height
        self.last_side = side
        self.need(top + height, time)
        return top

    def need(self, bottom, time):
        offset = max(0, round(bottom + 16 - VIEW_BOTTOM))
        if offset > self.offset:
            self.offset = offset
            self.scroll.append((time - 0.2, offset))

    def new_id(self, prefix):
        self.count += 1
        return f"{prefix}{self.count}"

    def appear(self, name, time, start, seconds=0.5, curve=SPRING):
        self.css.append(
            f"@keyframes {name}{{0%,{pct(time)}{{opacity:0;transform:{start};"
            f"animation-timing-function:{curve}}}{pct(time + seconds)},100%{{opacity:1;transform:none}}}}"
            f"#{name}{{animation-name:{name}}}")

    def group(self, x, y, name, side, inner, extra=""):
        self.body.append(
            f'<g transform="translate({x:.1f} {y})"><g id="{name}" class="a {side}"{extra}>{inner}</g></g>')

    # -- elements
    def bubble(self, time, side, lines):
        widths = [line_width(line) for line in lines]
        width = round(max(widths) + 2 * PAD_X)
        height = len(lines) * LINE_H + 2 * PAD_Y
        top = self.place(side, height, time)
        x = RIGHT - width if side == "r" else LEFT
        r, s = 18, 6
        if side == "r":
            path = (f"M{r},0h{width - 2 * r}a{r},{r} 0 0 1 {r},{r}v{height - r - s}a{s},{s} 0 0 1 -{s},{s}"
                    f"h-{width - r - s}a{r},{r} 0 0 1 -{r},-{r}v-{height - 2 * r}a{r},{r} 0 0 1 {r},-{r}z")
        else:
            path = (f"M{r},0h{width - 2 * r}a{r},{r} 0 0 1 {r},{r}v{height - 2 * r}a{r},{r} 0 0 1 -{r},{r}"
                    f"h-{width - r - s}a{s},{s} 0 0 1 -{s},-{s}v-{height - r - s}a{r},{r} 0 0 1 {r},-{r}z")
        fill, cls = ("user", "w") if side == "r" else ("agent", "t")
        inner = f'<path d="{path}" fill="var(--{fill})"/>'
        for index, line in enumerate(lines):
            markup = escape(line).replace(CODE, f'<tspan class="k">{CODE}</tspan>')
            inner += (f'<text class="{cls}" x="{PAD_X}" y="{PAD_Y + 15 + index * LINE_H}" '
                      f'textLength="{widths[index]:.1f}" data-w="{width - 2 * PAD_X + 4}">{markup}</text>')
        name = self.new_id("b")
        self.appear(name, time, "translateY(10px) scale(.86)")
        self.group(x, top, name, side, inner)

    def typing(self, start, end):
        """Three dots at the place of the next agent element."""
        top = self.y + (GAP if self.last_side == "l" else TURN_GAP)
        self.need(top + 36, start)
        name = self.new_id("y")
        self.css.append(
            f"@keyframes {name}{{0%,{pct(start)}{{opacity:0;transform:scale(.8);"
            f"animation-timing-function:{SPRING}}}{pct(start + 0.3)},{pct(end - 0.16)}{{opacity:1;transform:none}}"
            f"{pct(end - 0.02)},100%{{opacity:0;transform:none}}}}#{name}{{animation-name:{name}}}")
        dots = "".join(f'<circle class="dot d{i}" cx="{17 + i * 11}" cy="18" r="3.6"/>' for i in range(3))
        self.body.append(
            f'<g transform="translate({LEFT} {top})"><g id="{name}" class="a l ty">'
            f'<rect width="56" height="36" rx="18" fill="var(--agent)"/>{dots}</g></g>')

    def chips(self, time, items):
        top = self.place("l", CHIP_H, time)
        x = LEFT
        for tool, delay, work in items:
            start = time + delay
            width = round(30 + len(tool) * MONO * 0.62 + 12)
            name, spin, check = self.new_id("c"), self.new_id("s"), self.new_id("k")
            self.appear(name, start, "translateY(6px) scale(.9)", 0.4)
            self.css.append(
                f"@keyframes {spin}{{0%,{pct(start)}{{opacity:0}}{pct(start + 0.1)},{pct(start + work)}{{opacity:1}}"
                f"{pct(start + work + 0.1)},100%{{opacity:0}}}}#{spin}{{animation-name:{spin}}}")
            self.css.append(
                f"@keyframes {check}{{0%,{pct(start + work)}{{opacity:0;transform:scale(.3);"
                f"animation-timing-function:{SPRING}}}{pct(start + work + 0.35)},100%{{opacity:1;transform:none}}}}"
                f"#{check}{{animation-name:{check}}}")
            inner = (
                f'<rect width="{width}" height="{CHIP_H}" rx="13" fill="var(--chip)"/>'
                f'<g id="{spin}" class="a sp"><circle class="spin" cx="16" cy="13" r="5"/></g>'
                f'<g id="{check}" class="a ck"><path d="M11.5,13.2l3.2,3.2l6-6.6"/></g>'
                f'<text class="mono" x="30" y="17.2" data-w="{width - 36}">{tool}</text>')
            self.group(x, top, name, "l", inner)
            x += width + 8

    def card(self, time, width, height, inner, kind="x"):
        top = self.place("l", height, time)
        name = self.new_id(kind)
        self.appear(name, time, "translateX(-22px) scale(.97)", 0.6, EASE)
        frame = (f'<rect class="card" width="{width}" height="{height}" rx="14"/>')
        self.group(LEFT, top, name, "l", frame + inner)
        return name

    def event(self, time):
        tile = ('<g transform="translate(14 14)">'
                '<rect width="56" height="56" rx="11" fill="var(--tile)" stroke="var(--line)"/>'
                '<path d="M0,11a11,11 0 0 1 11,-11h34a11,11 0 0 1 11,11v8h-56z" fill="var(--red)"/>'
                '<text class="w" x="28" y="14" text-anchor="middle" style="font-size:10px;font-weight:700;'
                'letter-spacing:.6px">THU</text>'
                '<text class="t" x="28" y="46" text-anchor="middle" style="font-size:25px;font-weight:400">12</text>'
                '</g>')
        text = ('<text class="t b" x="84" y="30" data-w="200">Dinner with Maya</text>'
                '<text class="m s" x="84" y="49" data-w="200">7:30 to 9:30 PM</text>'
                '<circle cx="88" cy="63.5" r="3.5" fill="var(--red)"/>'
                '<text class="m s" x="97" y="68" data-w="190">Personal &#183; Luigi\'s</text>')
        self.card(time, 300, 84, tile + text)

    def reminder(self, time, done=False):
        title_id = strike = ""
        ring = '<circle cx="27" cy="31" r="10" fill="none" stroke="var(--ring)" stroke-width="1.6"/>'
        if done:
            fill, mark, title = self.new_id("f"), self.new_id("m"), self.new_id("n")
            tick = time + TICK_DELAY
            self.css.append(
                f"@keyframes {fill}{{0%,{pct(tick)}{{opacity:0;transform:scale(.2);"
                f"animation-timing-function:{SPRING}}}{pct(tick + 0.4)},100%{{opacity:1;transform:none}}}}"
                f"#{fill}{{animation-name:{fill}}}"
                f"@keyframes {mark}{{0%,{pct(tick + 0.15)}{{stroke-dashoffset:16}}"
                f"{pct(tick + 0.5)},100%{{stroke-dashoffset:0}}}}#{mark}{{animation-name:{mark}}}"
                f"@keyframes {title}{{0%,{pct(tick + 0.1)}{{fill:var(--text)}}"
                f"{pct(tick + 0.6)},100%{{fill:var(--muted)}}}}#{title}{{animation-name:{title}}}")
            ring += (f'<circle id="{fill}" class="a c" cx="27" cy="31" r="10.8" fill="var(--user)"/>'
                     f'<path id="{mark}" class="a tick" d="M22,31.3l3.6,3.6l6.6,-7.4"/>')
            title_id = f' id="{title}" style="fill:var(--muted)"'
            strike_id = self.new_id("z")
            self.css.append(
                f"@keyframes {strike_id}{{0%,{pct(tick + 0.15)}{{transform:scaleX(0);"
                f"animation-timing-function:{EASE}}}{pct(tick + 0.55)},100%{{transform:none}}}}"
                f"#{strike_id}{{animation-name:{strike_id}}}")
            length = text_width("Buy flowers", FONT) + 2
            strike = (f'<path id="{strike_id}" class="a st" d="M49,23.5h{length:.1f}" '
                      'stroke="var(--muted)" stroke-width="1.2"/>')
        text = (f'<text class="t{" a" if done else ""}"{title_id} x="50" y="28" data-w="230">Buy flowers</text>{strike}'
                '<text class="m s" x="50" y="46" data-w="230">Thursday, 6:00 PM &#183; Reminders</text>')
        self.card(time, 300, 62, ring + text)

    def draft(self, time):
        inner = ('<circle cx="33" cy="33" r="19" fill="url(#av)"/>'
                 '<text class="w" x="33" y="38" text-anchor="middle" style="font-size:14px;font-weight:600"'
                 ' data-w="30">MC</text>'
                 '<text class="t b" x="62" y="30" data-w="180">Maya Chen</text>'
                 '<text class="m s" x="62" y="47" data-w="180">maya.chen@example.com</text>'
                 '<rect x="268" y="15" width="50" height="22" rx="11" fill="var(--chip)"/>'
                 '<text class="m" x="293" y="30" text-anchor="middle" style="font-size:12px;font-weight:600"'
                 ' data-w="40">Draft</text>'
                 '<path d="M14,64.5h304" stroke="var(--line)"/>'
                 '<text class="t s" x="14" y="86" style="font-weight:600" data-w="300">Dinner on Thursday</text>'
                 '<text class="m s" x="14" y="105" data-w="304">Luigi\'s, 7:30 PM. I am bringing the appetite.</text>')
        self.card(time, 332, 120, inner)

    # -- assembly
    def build(self):
        for index, (time, kind, payload) in enumerate(SCRIPT):
            if kind == "user":
                self.bubble(time, "r", payload)
                self.typing(time + TYPING_AFTER, SCRIPT[index + 1][0])
            elif kind == "agent":
                self.bubble(time, "l", payload)
            elif kind == "chips":
                self.chips(time, payload)
            elif kind == "event":
                self.event(time)
            elif kind == "reminder":
                self.reminder(time)
            elif kind == "done":
                self.reminder(time, done=True)
            elif kind == "draft":
                self.draft(time)
        frames = ["0%{transform:translateY(0)}"]
        previous, clock = 0, 0.0
        for time, offset in self.scroll:
            start = max(time, clock + 0.02)
            frames.append(f"{pct(start)}{{transform:translateY(-{previous}px);animation-timing-function:{EASE}}}")
            frames.append(f"{pct(start + 0.55)}{{transform:translateY(-{offset}px)}}")
            previous, clock = offset, start + 0.55
        frames.append(f"100%{{transform:translateY(-{previous}px)}}")
        self.css.append("@keyframes scroll{" + "".join(frames) + "}")
        self.css.append(f"@keyframes fade{{0%,{pct(FADE_AT)}{{opacity:1}}{pct(FADE_AT + 0.6)},100%{{opacity:0}}}}")
        return previous


def variables(palette):
    return "".join(f"--{key}:{value};" for key, value in palette.items())


def render(scheme):
    builder = Builder()
    final_scroll = builder.build()
    if scheme == "light":
        colors = f"svg{{{variables(LIGHT)}}}"
    elif scheme == "dark":
        colors = f"svg{{{variables(DARK)}}}"
    else:
        colors = f"svg{{{variables(LIGHT)}}}@media (prefers-color-scheme:dark){{svg{{{variables(DARK)}}}}}"
    style = (
        colors
        + f"text{{font-family:{SANS};font-size:{FONT}px}}"
        ".t{fill:var(--text)}.m{fill:var(--muted)}.w{fill:#fff}.b{font-weight:600}.s{font-size:13px}"
        f".mono{{font-family:{MONO_FONT};font-size:{MONO}px;fill:var(--text)}}"
        f".k{{font-family:{MONO_FONT};font-size:{CODE_SIZE}px}}"
        ".card{fill:var(--card);stroke:var(--edge);stroke-opacity:.07;filter:url(#cs)}"
        ".dot{fill:var(--muted)}.fs{stop-color:var(--win)}"
        ".spin{fill:none;stroke:var(--muted);stroke-width:1.8;stroke-linecap:round;stroke-dasharray:20 12;"
        "transform-box:fill-box;transform-origin:center;animation:spin .8s linear infinite}"
        ".ck path{fill:none;stroke:var(--user);stroke-width:2;stroke-linecap:round;stroke-linejoin:round}"
        ".tick{fill:none;stroke:#fff;stroke-width:2;stroke-linecap:round;stroke-linejoin:round;"
        "stroke-dasharray:16;stroke-dashoffset:0}"
        f".a{{animation-duration:{DURATION}s;animation-iteration-count:infinite;animation-timing-function:linear;"
        "transform-box:fill-box}"
        ".st{transform-origin:0% 50%}.l{transform-origin:0% 100%}.r{transform-origin:100% 100%}.c,.ck{transform-origin:center}"
        ".ty,.sp{opacity:0}"
        f"#chat{{transform:translateY(-{final_scroll}px);animation-name:scroll}}"
        "#stage{animation-name:fade}"
        ".d0{animation:blink 1.2s ease-in-out infinite}.d1{animation:blink 1.2s ease-in-out .18s infinite}"
        ".d2{animation:blink 1.2s ease-in-out .36s infinite}"
        "@keyframes blink{0%,60%,100%{opacity:.35;transform:none}30%{opacity:1;transform:translateY(-2.5px)}}"
        "@keyframes spin{to{transform:rotate(360deg)}}"
        + "".join(builder.css)
        + "@media (prefers-reduced-motion:reduce){*{animation:none!important}}"
    )
    x, y, w, h, r = WIN_X, WIN_Y, WIN_W, WIN_H, WIN_R
    window = f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}"'
    bar = (f"M{x},{y + BAR_H}v-{BAR_H - r}a{r},{r} 0 0 1 {r},-{r}h{w - 2 * r}a{r},{r} 0 0 1 {r},{r}v{BAR_H - r}z")
    composer = (f"M{x},{VIEW_BOTTOM}h{w}v{COMPOSER_H - r}a{r},{r} 0 0 1 -{r},{r}h-{w - 2 * r}"
                f"a{r},{r} 0 0 1 -{r},-{r}z")
    lights = "".join(f'<circle cx="{x + 22 + i * 20}" cy="{y + 26}" r="6" fill="{color}"/>'
                     for i, color in enumerate(("#ff5f57", "#febc2e", "#28c840")))
    center = x + w / 2
    brand = (f'<g transform="translate({center - 52:.0f} {y + 15}) scale(.34375)">'
             '<rect width="64" height="64" rx="15" fill="#10212b"/><g transform="translate(0 3)">'
             '<path d="M21 36h23a8.5 8.5 0 0 0 1.2-16.9A12.5 12.5 0 0 0 21.3 16.6 9.8 9.8 0 0 0 21 36z" '
             'fill="none" stroke="#f8fafc" stroke-width="4.5" stroke-linejoin="round"/>'
             '<path d="M32 36v13M14 49h36" fill="none" stroke="#f8fafc" stroke-width="4" stroke-linecap="round"/>'
             '<circle cx="14" cy="49" r="5.5" fill="#2dd4bf"/><circle cx="32" cy="49" r="5.5" fill="#2dd4bf"/>'
             '<circle cx="50" cy="49" r="5.5" fill="#2dd4bf"/></g></g>')
    send_x = x + w - 22 - 15
    parts = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" '
        'aria-labelledby="t d">',
        '<title id="t">icloud-mcp chat demo</title>',
        '<desc id="d">A simulated chat. The user asks for a free evening for a dinner. The agent calls '
        'search_events and find_free_slots, then create_event. It adds a reminder with create_reminder, '
        'finds a contact with search_contacts and saves a mail draft with create_draft. It does not send the '
        'mail, because the mail.send permission is not granted. Last, update_reminder completes the reminder. '
        'All names and data are fictional.</desc>',
        f"<style>{style}</style>",
        '<defs>'
        '<filter id="ws" x="-10%" y="-10%" width="120%" height="125%" color-interpolation-filters="sRGB">'
        '<feDropShadow dx="0" dy="1" stdDeviation="1.5" flood-opacity=".14"/>'
        '<feDropShadow dx="0" dy="6" stdDeviation="7" flood-opacity=".08"/>'
        '<feDropShadow dx="0" dy="20" stdDeviation="16" flood-opacity=".16"/></filter>'
        '<filter id="cs" x="-10%" y="-20%" width="120%" height="150%" color-interpolation-filters="sRGB">'
        '<feDropShadow dx="0" dy="1" stdDeviation=".8" flood-opacity=".06"/>'
        '<feDropShadow dx="0" dy="5" stdDeviation="6" flood-opacity=".09"/></filter>'
        '<linearGradient id="fd" x1="0" y1="0" x2="0" y2="1"><stop class="fs" offset="0"/>'
        '<stop class="fs" offset="1" stop-opacity="0"/></linearGradient>'
        '<linearGradient id="av" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#a9adb9"/>'
        '<stop offset="1" stop-color="#858994"/></linearGradient>'
        f'<clipPath id="cw">{window}/></clipPath></defs>',
        f'{window} fill="var(--win)" filter="url(#ws)"/>',
        f'<g clip-path="url(#cw)"><g id="stage" class="a"><g id="chat" class="a">{"".join(builder.body)}</g></g>',
        f'<rect x="{x}" y="{y + BAR_H}" width="{w}" height="{FADE_H}" fill="url(#fd)"/>',
        f'<path d="{bar}" fill="var(--bar)"/>',
        f'<path d="M{x},{y + BAR_H}.5h{w}" stroke="var(--edge)" stroke-opacity=".1"/>',
        f'<path d="{composer}" fill="var(--win)"/></g>',
        lights, brand,
        f'<text class="t" x="{center - 23:.0f}" y="{y + 31}" style="font-size:13.5px;font-weight:600" '
        'data-w="90">icloud-mcp</text>',
        f'<text class="m" x="{x + w - 18}" y="{y + 30.5}" text-anchor="end" style="font-size:12px" '
        'data-w="110">assistant preset</text>',
        f'<rect x="{x + 22}" y="{VIEW_BOTTOM + 12}.5" width="{w - 44 - 40}" height="35" rx="17.5" fill="none" '
        'stroke="var(--line)"/>',
        f'<text class="m" x="{x + 38}" y="{VIEW_BOTTOM + 35}" data-w="100">Message</text>',
        f'<circle cx="{send_x}" cy="{VIEW_BOTTOM + 30}" r="15" fill="var(--user)"/>',
        f'<path d="M{send_x},{VIEW_BOTTOM + 37}v-13m-5.5,5.5l5.5,-5.5l5.5,5.5" fill="none" stroke="#fff" '
        'stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/>',
        f'{window} fill="none" stroke="var(--edge)" stroke-opacity="var(--edgeo)"/>',
        "</svg>",
    ]
    return "\n".join(parts) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--scheme", choices=("auto", "light", "dark"), default="auto",
                        help="auto follows the viewer; light and dark force one palette for previews")
    parser.add_argument("-o", "--output", default=str(ASSET))
    args = parser.parse_args()
    svg = render(args.scheme)
    svg.encode("ascii")
    Path(args.output).write_text(svg, encoding="ascii")
    print(f"{args.output}: {len(svg)} bytes, loop {DURATION}s")


if __name__ == "__main__":
    main()
