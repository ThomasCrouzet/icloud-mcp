#!/usr/bin/env python3
"""Record the README terminal demo from the real binary.

The script runs each command of STEPS in one bash process and captures the
real output. It writes an animated SVG, a text transcript, and the raw
capture. It needs no Apple Account and no network: the server starts with
placeholder values and answers initialize and tools/list locally.

Usage:
  go build -ldflags '-X main.version=v1.9.0' -o /tmp/demo/icloud-mcp ./cmd/icloud-mcp
  python3 scripts/demo/make_demo.py --binary /tmp/demo/icloud-mcp

Requirements: bash and jq.
"""
import argparse
import json
import os
import subprocess
import tempfile
from html import escape
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SEPARATOR = "\x1e"

REQUESTS = [
    {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-06-18", "capabilities": {},
        "clientInfo": {"name": "demo", "version": "1.0"}}},
    {"jsonrpc": "2.0", "method": "notifications/initialized"},
    {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
]

# Each scene is one screen. Each step is one command that bash runs as shown.
SCENES = [
    ["icloud-mcp -version"],
    ["icloud-mcp setup --help"],
    ["icloud-mcp config --host hermes --email demo@example.com --command /usr/local/bin/icloud-mcp"],
    [
        "# Start the server with placeholder values. Send initialize, then tools/list.",
        "export ICLOUD_EMAIL=demo@example.com ICLOUD_PASSWORD=file://$PWD/password ICLOUD_MCP_READ_ONLY=true",
        "icloud-mcp < tools-list.jsonl 2>/dev/null | jq -r '.result.tools[]?.name'",
    ],
]

FONT_SIZE = 14
CHAR_W = 8.4
LINE_H = 19
PAD_X = 20
TOP = 52
TYPE_SECONDS_PER_CHAR = 0.025
PAUSE_AFTER_TYPING = 0.4
HOLD_BASE = 2.0
HOLD_PER_LINE = 0.17


def capture(binary):
    """Run every step in one bash process. Return [[(command, output)]]."""
    steps = [step for scene in SCENES for step in scene]
    with tempfile.TemporaryDirectory(prefix="icloud-mcp-demo-") as tmp:
        work = Path(tmp)
        bin_dir = work / "bin"
        bin_dir.mkdir()
        os.symlink(Path(binary).resolve(), bin_dir / "icloud-mcp")
        password = work / "password"
        password.write_text("abcd-efgh-ijkl-mnop\n")
        password.chmod(0o600)
        (work / "tools-list.jsonl").write_text(
            "".join(json.dumps(request, separators=(",", ":")) + "\n" for request in REQUESTS))
        script = "".join(f"{{ :\n{step}\n}} 2>&1\nprintf '\\036'\n" for step in steps)
        env = {"PATH": f"{bin_dir}:/usr/bin:/bin", "HOME": "/home/demo", "LC_ALL": "C"}
        result = subprocess.run(["bash", "-c", script], cwd=work, env=env, check=True,
                                capture_output=True, text=True, timeout=60)
    outputs = result.stdout.split(SEPARATOR)[:-1]
    if len(outputs) != len(steps):
        raise SystemExit(f"expected {len(steps)} outputs, got {len(outputs)}")
    pairs = iter(zip(steps, (output.rstrip("\n") for output in outputs)))
    return [[next(pairs) for _ in scene] for scene in SCENES]


def transcript(scenes):
    lines = []
    for scene in scenes:
        for command, output in scene:
            lines.append(f"$ {command}")
            if output:
                lines.append(output)
        lines.append("")
    return "\n".join(lines).rstrip("\n") + "\n"


def render_svg(scenes):
    cols = max(len(line) for scene in scenes for command, output in scene
               for line in [f"$ {command}", *output.split("\n")])
    rows = max(sum(1 + (len(output.split("\n")) if output else 0) for _, output in scene)
               for scene in scenes)
    width = round(cols * CHAR_W + 2 * PAD_X)
    height = TOP + rows * LINE_H + 16

    # Timeline: type each command, show its output, hold, then the next scene.
    clock = 0.0
    plan = []
    for scene in scenes:
        start = clock
        items = []
        for command, output in scene:
            typed = len(command) * TYPE_SECONDS_PER_CHAR
            items.append((clock, clock + typed))
            clock += typed + PAUSE_AFTER_TYPING
        lines = sum(len(output.split("\n")) for _, output in scene if output)
        clock += HOLD_BASE + HOLD_PER_LINE * lines
        plan.append((start, clock, items))
    total = clock

    def pct(seconds):
        return f"{100 * seconds / total:.2f}%"

    css = [
        "text{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,'DejaVu Sans Mono',monospace;"
        f"font-size:{FONT_SIZE}px;fill:#c9d1d9;white-space:pre}}",
        ".p{fill:#3fb950}.c{fill:#f0f6fc}.k{fill:#8b949e}.s{visibility:hidden}",
        f".s,.o,.m{{animation-duration:{total:.2f}s;animation-iteration-count:infinite;"
        "animation-timing-function:step-end}",
    ]
    body = []
    for index, (scene, (start, end, items)) in enumerate(zip(scenes, plan)):
        css.append(f"@keyframes s{index}{{0%{{visibility:hidden}}{pct(start)}{{visibility:visible}}"
                   f"{pct(end)}{{visibility:hidden}}}}")
        css.append(f"#s{index}{{animation-name:s{index}}}")
        last = " l" if index == len(scenes) - 1 else ""
        body.append(f'<g id="s{index}" class="s{last}">')
        row = 0
        for step, ((command, output), (type_start, type_end)) in enumerate(zip(scene, items)):
            name = f"{index}_{step}"
            y = TOP + row * LINE_H
            span = len(command) * CHAR_W
            x = PAD_X + 2 * CHAR_W
            kind = "k" if command.startswith("#") else "c"
            body.append(f'<text x="{PAD_X}" y="{y}" class="p">$</text>')
            body.append(f'<text x="{x:.1f}" y="{y}" class="{kind}" textLength="{span:.1f}">'
                        f"{escape(command)}</text>")
            # A cover the color of the screen hides the line. It moves right,
            # one character per step, from the prompt to the end of the command.
            cover = span + 2 * CHAR_W + 4
            css.append(f"@keyframes m{name}{{0%,{pct(type_start)}{{transform:translateX(0);"
                       f"animation-timing-function:steps({len(command) + 2})}}"
                       f"{pct(type_end)},100%{{transform:translateX({cover:.1f}px)}}}}")
            css.append(f"#m{name}{{animation-name:m{name}}}")
            body.append(f'<rect id="m{name}" class="m" x="{PAD_X - 1}" y="{y - 14}" '
                        f'width="{cover:.1f}" height="{LINE_H}" fill="#0d1117"/>')
            row += 1
            if not output:
                continue
            css.append(f"@keyframes o{name}{{0%{{visibility:hidden}}"
                       f"{pct(type_end + PAUSE_AFTER_TYPING)}{{visibility:inherit}}}}")
            css.append(f"#o{name}{{animation-name:o{name}}}")
            body.append(f'<g id="o{name}" class="o">')
            for line in output.split("\n"):
                if line:
                    body.append(f'<text x="{PAD_X}" y="{TOP + row * LINE_H}">{escape(line)}</text>')
                row += 1
            body.append("</g>")
        body.append("</g>")
    # Without motion, show the last scene complete.
    css.append("@media (prefers-reduced-motion:reduce){.s,.o,.m{animation:none}"
               ".m{display:none}.l{visibility:visible}}")

    title = "icloud-mcp terminal demo"
    desc = ("Four commands run in a terminal: icloud-mcp -version prints v1.9.0, "
            "setup --help lists the setup options, config --host hermes prints a "
            "read-only Hermes Agent block, and a tools/list request returns the eight default "
            "Calendar tools.")
    return "\n".join([
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {width} {height}" '
        f'width="{width}" height="{height}" xml:space="preserve" role="img" aria-labelledby="t d">',
        f'<title id="t">{title}</title>',
        f'<desc id="d">{desc}</desc>',
        f"<style>{''.join(css)}</style>",
        f'<rect width="{width}" height="{height}" rx="10" fill="#0d1117"/>',
        f'<rect width="{width}" height="30" rx="10" fill="#161b22"/>',
        f'<rect y="20" width="{width}" height="10" fill="#161b22"/>',
        '<circle cx="20" cy="15" r="6" fill="#484f58"/><circle cx="40" cy="15" r="6" fill="#484f58"/>'
        '<circle cx="60" cy="15" r="6" fill="#484f58"/>',
        f'<text x="{width / 2:.0f}" y="20" text-anchor="middle" class="k">icloud-mcp v1.9.0</text>',
        *body,
        "</svg>",
    ]) + "\n"


def main():
    parser = argparse.ArgumentParser(description="Record the README terminal demo from the real binary.")
    parser.add_argument("--binary", required=True, help="path of the built icloud-mcp binary")
    parser.add_argument("--out-dir", default=str(ROOT / "docs" / "assets" / "demo"))
    parser.add_argument("--raw", help="also write the raw capture as JSON to this path")
    args = parser.parse_args()

    scenes = capture(args.binary)
    out_dir = Path(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "icloud-mcp-demo.svg").write_text(render_svg(scenes))
    (out_dir / "icloud-mcp-demo.txt").write_text(transcript(scenes))
    if args.raw:
        Path(args.raw).write_text(json.dumps(scenes, indent=2) + "\n")
    print(f"wrote {out_dir}/icloud-mcp-demo.svg and icloud-mcp-demo.txt")


if __name__ == "__main__":
    main()
