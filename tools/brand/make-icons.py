#!/usr/bin/env python3
"""Derive every antro logo asset from the single source image assets/logo-source.png.

To swap the logo: replace assets/logo-source.png (wordmark artwork on black), keep the
mark (symbol) in the upper part and the wordmark below it, then run:
    python tools/brand/make-icons.py
Needs Pillow (pip install pillow). Outputs are committed so building needs no Python.
"""
from pathlib import Path
from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "assets" / "logo-source.png"
RED = (232, 69, 44)
GREY = (217, 217, 217)
MARK_ROWS = 0.565  # fraction of image height where the mark ends and the wordmark begins


def cut_out(im):
    """Black background -> transparent (alpha from brightness, colour un-premultiplied)."""
    im = im.convert("RGB")
    px = im.load()
    out = Image.new("RGBA", im.size)
    po = out.load()
    for y in range(im.height):
        for x in range(im.width):
            r, g, b = px[x, y]
            lum = max(r, g, b)
            if lum < 8:
                continue
            fg = RED if r > g * 2 else GREY  # the logo uses exactly these two colours
            po[x, y] = fg + (min(255, lum * 255 // max(fg)),)
    return out


def bbox_of(im):
    return im.getchannel("A").point(lambda v: 255 if v > 24 else 0).getbbox()


def square(im, size, pad=0.0):
    side = max(im.size)
    canvas = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    canvas.paste(im, ((side - im.width) // 2, (side - im.height) // 2))
    inner = int(size * (1 - 2 * pad))
    canvas = canvas.convert('RGBa').resize((inner, inner), Image.LANCZOS).convert('RGBA')
    out = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    out.paste(canvas, ((size - inner) // 2, (size - inner) // 2), canvas)
    return out


def app_tile(mark, size):
    """Black rounded tile holding the mark: used for the .exe, installer and shortcut icons."""
    big = size * 4
    tile = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    ImageDraw.Draw(tile).rounded_rectangle((0, 0, big - 1, big - 1), radius=int(big * 0.22), fill=(10, 10, 12, 255))
    m = square(mark, big, pad=0.17)
    tile.alpha_composite(m)
    return tile.convert('RGBa').resize((size, size), Image.LANCZOS).convert('RGBA')


def main():
    src = cut_out(Image.open(SRC))
    h = src.height
    mark = src.crop((0, 0, src.width, int(h * MARK_ROWS)))
    mark = mark.crop(bbox_of(mark))
    word = src.crop((0, int(h * MARK_ROWS), src.width, h))
    word = word.crop(bbox_of(word))
    word_only = src.crop((0, int(h * MARK_ROWS), src.width, h))  # includes tagline
    brand = ROOT / "assets" / "brand"
    static = ROOT / "internal" / "web" / "static"
    square(mark, 512).save(brand / "mark.png")
    full = src.crop(bbox_of(src))
    full.save(brand / "wordmark.png")
    square(mark, 128, pad=0.04).save(static / "logo-mark.png")
    square(mark, 64, pad=0.04).save(static / "favicon.png")
    tile = app_tile(mark, 1024)
    tile.save(ROOT / "assets" / "antro.png")
    tile.resize((256, 256), Image.LANCZOS).save(ROOT / "winres" / "icon.png")
    sizes = [16, 24, 32, 48, 64, 128, 256]
    app_tile(mark, 256).save(ROOT / "tools" / "installer" / "antro.ico", sizes=[(s, s) for s in sizes])
    app_tile(mark, 64).save(static / "favicon.ico", sizes=[(s, s) for s in (16, 32, 48, 64)])


if __name__ == "__main__":
    main()
