#!/usr/bin/env python3
"""Draws Tack's icon and rasterises it: python3 assets/tackicon/build.py (a Mac with Chrome).

A "T" built from four separate rounded pieces, each its own colour, on a
near-white tile: a mark of its own that says chat and Teams at a glance.
"""
import os, shutil, struct, subprocess, tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
INDIGO, TEAL, CORAL, AMBER = "#5B5FC7", "#1FB89A", "#F2606A", "#F6B03C"


def glyph(small):
    w = 176 if small else 156  # the pieces' thickness
    top, gap = 300, 30 if small else 34
    h = w / 2
    bar = lambda x0, y0, x1, y1, c: f'<path d="M{x0} {y0}L{x1} {y1}" stroke="{c}" stroke-width="{w}" stroke-linecap="round"/>'
    left, right = 210 + h, 814 - h
    split = 560  # the crossbar's two pieces aren't equal: the longer one holds the stem
    return "".join([
        bar(left, top, split - gap / 2 - h, top, INDIGO),
        bar(split + gap / 2 + h, top, right, top, TEAL),
        bar(split - gap / 2 - h, top + w + gap, split - gap / 2 - h, 806 - h, CORAL),
        f'<circle cx="{split + gap / 2 + h}" cy="{top + w + gap}" r="{h}" fill="{AMBER}"/>',
    ])


def svg(mac, small):
    # Apple's grid: an 824 tile with 100 of margin; elsewhere full bleed
    tile = '<rect x="100" y="100" width="824" height="824" rx="186" fill="url(#g)"/>' if mac else '<rect width="1024" height="1024" rx="225" fill="url(#g)"/>'
    inner = f'<g transform="translate(512 512) scale({0.98 if mac else 1.18}) translate(-512 -514)" fill="none">{glyph(small)}</g>'
    return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024"><title>Tack</title>'
            '<defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#FFFFFF"/><stop offset="1" stop-color="#ECECF6"/></linearGradient></defs>'
            f'{tile}{inner}</svg>')


def main():
    tmp = tempfile.mkdtemp()
    try:
        big = {}
        for mac in (False, True):
            for small in (False, True):
                name = f"tack{'-macos' if mac else ''}{'-small' if small else ''}"
                src = os.path.join(HERE, name + ".svg")
                open(src, "w").write(svg(mac, small) + "\n")
                page = os.path.join(tmp, name + ".html")
                open(page, "w").write(f'<body style="margin:0"><img src="file://{src}" width=1024 height=1024 style="display:block">')
                out = os.path.join(tmp, name + ".png")
                subprocess.run([CHROME, "--headless=new", f"--user-data-dir={tmp}/p", "--allow-file-access-from-files", "--hide-scrollbars", "--force-device-scale-factor=1",
                                "--default-background-color=00000000", "--window-size=1024,1024", f"--screenshot={out}", "file://" + page],
                               check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=60)
                big[mac, small] = out

        def png(mac, n, dst):
            subprocess.run(["sips", "-z", str(n), str(n), big[mac, n <= 32], "--out", dst], check=True, stdout=subprocess.DEVNULL)
            return dst
        for n in (32, 64, 128, 512):
            png(True, n, os.path.join(HERE, f"tack-{n}.png"))
        iconset = os.path.join(tmp, "tack.iconset")
        os.mkdir(iconset)
        for n in (16, 32, 128, 256, 512):
            png(True, n, f"{iconset}/icon_{n}x{n}.png")
            png(True, n * 2, f"{iconset}/icon_{n}x{n}@2x.png")
        subprocess.run(["iconutil", "-c", "icns", iconset, "-o", os.path.join(HERE, "tack.icns")], check=True)
        # .ico: PNG frames, which Windows reads since Vista
        frames = [(n, open(png(False, n, f"{tmp}/{n}.png"), "rb").read()) for n in (16, 24, 32, 48, 64, 128, 256)]
        off, head, body = 6 + 16 * len(frames), struct.pack("<HHH", 0, 1, len(frames)), b""
        for n, b in frames:
            head += struct.pack("<BBBBHHII", n % 256, n % 256, 0, 0, 1, 32, len(b), off + len(body))
            body += b
        open(os.path.join(HERE, "tack.ico"), "wb").write(head + body)
        shutil.copy(big[True, False], "/tmp/tack-preview.png")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


main()
