#!/usr/bin/env python3
"""Generate the Vigil application and tray icons without external assets.

The mark is a rounded midnight-teal tile holding a gauge ring and a pulse
trace: monitoring and tuning in one symbol. Run from the repository root:

    python scripts/make_icon.py

Outputs:
    apps/vigil/assets/icon.png       512 px app icon
    apps/vigil/assets/tray-32.png    32 px tray icon
    apps/vigil/assets/tray-64.png    64 px tray icon
    apps/vigil/assets/vigil.ico      multi-size Windows icon
    docs/assets/icon.png             README / site icon
"""
from __future__ import annotations

import math
import os

from PIL import Image, ImageDraw, ImageFilter

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ASSETS = os.path.join(ROOT, "apps", "vigil", "assets")
DOCS = os.path.join(ROOT, "docs", "assets")
S = 1024


def lerp(a: int, b: int, t: float) -> int:
    return int(round(a + (b - a) * t))


def tile(size: int) -> Image.Image:
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    px = img.load()
    top = (0x0A, 0x12, 0x20)
    bottom = (0x0B, 0x3A, 0x3C)
    for y in range(size):
        for x in range(size):
            t = 0.65 * (y / (size - 1)) + 0.35 * (1 - x / (size - 1))
            t = min(1.0, max(0.0, t))
            px[x, y] = (
                lerp(top[0], bottom[0], t),
                lerp(top[1], bottom[1], t),
                lerp(top[2], bottom[2], t),
                255,
            )
    return img


def rounded_mask(size: int, radius: int) -> Image.Image:
    mask = Image.new("L", (size, size), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, size - 1, size - 1], radius=radius, fill=255)
    return mask


def draw_mark(img: Image.Image, size: int) -> None:
    d = ImageDraw.Draw(img)
    scale = size / S
    cx = cy = size / 2
    # soft teal glow behind the ring
    glow = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    r = 300 * scale
    gd.ellipse([cx - r, cy - r, cx + r, cy + r], fill=(0x2D, 0xD4, 0xBF, 70))
    glow = glow.filter(ImageFilter.GaussianBlur(90 * scale))
    img.alpha_composite(glow)
    d = ImageDraw.Draw(img)

    # gauge ring: 280 degree arc with a gap at lower-right
    r = 290 * scale
    w = max(4, int(96 * scale))
    box = [cx - r, cy - r, cx + r, cy + r]
    d.arc(box, start=-46, end=234, fill=(0x2D, 0xD4, 0xBF, 255), width=w)
    # dim remainder of the track
    d.arc(box, start=234, end=314, fill=(0x2D, 0xD4, 0xBF, 80), width=w)

    # pulse trace across the ring centre
    pts = [
        (-230, 18), (-135, 18), (-92, -78), (-38, 112), (14, -28),
        (58, 18), (150, 18), (205, -14),
    ]
    poly = [((cx + x * scale), (cy + y * scale)) for x, y in pts]
    lw = max(3, int(58 * scale))
    d.line(poly, fill=(0xEC, 0xFE, 0xFF, 255), width=lw, joint="curve")
    for px, py in (poly[0], poly[-1]):
        rr = lw / 2
        d.ellipse([px - rr, py - rr, px + rr, py + rr], fill=(0xEC, 0xFE, 0xFF, 255))

    # small status dot on the ring gap
    dx, dy = cx + 245 * scale * math.cos(math.radians(-16)), cy + 245 * scale * math.sin(math.radians(-16))
    dr = 34 * scale
    d.ellipse([dx - dr, dy - dr, dx + dr, dy + dr], fill=(0x5E, 0xEA, 0xD4, 255))


def render(size: int) -> Image.Image:
    base = tile(S)
    draw_mark(base, S)
    mask = rounded_mask(S, int(S * 0.225))
    base.putalpha(mask)
    if size != S:
        return base.resize((size, size), Image.LANCZOS)
    return base


def main() -> None:
    os.makedirs(ASSETS, exist_ok=True)
    os.makedirs(DOCS, exist_ok=True)
    master = render(S)
    master.resize((512, 512), Image.LANCZOS).save(os.path.join(ASSETS, "icon.png"))
    master.resize((512, 512), Image.LANCZOS).save(os.path.join(DOCS, "icon.png"))
    master.resize((64, 64), Image.LANCZOS).save(os.path.join(ASSETS, "tray-64.png"))
    master.resize((32, 32), Image.LANCZOS).save(os.path.join(ASSETS, "tray-32.png"))
    master.resize((16, 16), Image.LANCZOS).save(os.path.join(ASSETS, "tray-16.png"))
    ico_sizes = [(256, 256), (128, 128), (64, 64), (48, 48), (32, 32), (16, 16)]
    master.resize((256, 256), Image.LANCZOS).save(
        os.path.join(ASSETS, "vigil.ico"), format="ICO", sizes=ico_sizes
    )
    print("icons written to", ASSETS)


if __name__ == "__main__":
    main()
