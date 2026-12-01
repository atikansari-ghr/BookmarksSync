#!/usr/bin/env python3
"""Palette-compress screenshots and drop every metadata chunk (run: python3 -I scripts/optimize_screenshots.py).

Processes docs/screenshots and docs/guides/*/images. Pillow re-encodes each PNG from
pixels only, so no text, EXIF or timestamp chunk survives. Requires Pillow.
"""
import glob
import os
import sys

from PIL import Image

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PATTERNS = ('docs/screenshots/*.png', 'docs/guides/user/images/*.png', 'docs/guides/admin/images/*.png')


def main():
    before = after = 0
    for pattern in PATTERNS:
        for path in sorted(glob.glob(os.path.join(ROOT, pattern))):
            before += os.path.getsize(path)
            with Image.open(path) as im:
                rgb = im.convert('RGB')
            rgb.quantize(colors=256, method=Image.Quantize.FASTOCTREE, dither=Image.Dither.NONE).save(path, optimize=True)
            after += os.path.getsize(path)
    print(f'screenshots: {before // 1024} KiB -> {after // 1024} KiB')
    return 0


if __name__ == '__main__':
    sys.exit(main())
