#!/usr/bin/env python3
"""Draws the Chrome extension's icons from the app's "P" (resources/icon.svg).

The app icon is a blue P on a white card with a wide margin; at 16 px in the
toolbar that P is a few pixels. Here the card is blue and fills the canvas,
and the P is white and large, so the icon reads at every size.

    python3 scripts/make-extension-icons.py
"""

from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parent.parent / "extension" / "chrome" / "icons"
S = 1024  # drawing size; each icon is drawn at 8x and downsampled
TOP, BOTTOM = (0x4F, 0x8D, 0xFF), (0x1F, 0x4F, 0xE0)


def gradient(size):
    g = Image.new("RGB", (1, size))
    for y in range(size):
        t = y / (size - 1)
        g.putpixel((0, y), tuple(round(a + (b - a) * t) for a, b in zip(TOP, BOTTOM)))
    return g.resize((size, size))


def glyph(draw, scale, cx, cy, fill):
    """The P of resources/icon.svg, centred on (cx, cy) and scaled."""

    def p(x, y):
        return (cx + (x - 512) * scale, cy + (y - 512) * scale)

    r = lambda v: v * scale
    # stem: rounded on the left like the app icon
    x0, y0 = p(256, 236)
    x1, y1 = p(440, 788)
    draw.rounded_rectangle((x0, y0, x1, y1), radius=r(52), fill=fill, corners=(True, True, True, True))
    # bowl: a bar ending in a half circle
    bx0, by0 = p(478, 236)
    bx1, by1 = p(598, 576)
    draw.rounded_rectangle((bx0, by0, bx1, by1), radius=r(14), fill=fill)
    ex0, ey0 = p(598 - 170, 406 - 170)
    ex1, ey1 = p(598 + 170, 406 + 170)
    draw.pieslice((ex0, ey0, ex1, ey1), start=-90, end=90, fill=fill)
    # dot
    dx0, dy0 = p(563 - 85, 703 - 85)
    dx1, dy1 = p(563 + 85, 703 + 85)
    draw.ellipse((dx0, dy0, dx1, dy1), fill=fill)


def icon(size, inset):
    """inset: the transparent margin around the card, as a share of size."""
    big = size * 8
    img = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    m = round(big * inset)
    card = big - 2 * m
    mask = Image.new("L", (card, card), 0)
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, card - 1, card - 1), radius=card * 0.23, fill=255)
    img.paste(gradient(card), (m, m), mask)
    # the P fills about 62% of the card's height
    glyph(ImageDraw.Draw(img), card * 0.62 / 552, big / 2, big / 2, (255, 255, 255, 255))
    return img.resize((size, size), Image.LANCZOS)


def main():
    # Toolbar sizes use the whole canvas; the store and extensions page
    # (128, 48) keep Chrome's suggested margin for a drop shadow.
    for size, inset in ((16, 0.0), (32, 0.0), (48, 0.04), (128, 0.0625)):
        icon(size, inset).save(OUT / f"icon{size}.png", optimize=True)
    print("wrote", OUT)


if __name__ == "__main__":
    main()
