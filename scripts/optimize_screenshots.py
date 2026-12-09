#!/usr/bin/env python3
"""Palette-compress screenshots and drop every metadata chunk (run: python3 -I scripts/optimize_screenshots.py).

Processes docs/screenshots, docs/guides/*/images and docs/images/readme, or only the
directories given as arguments (relative to the repository root). Pillow re-encodes each PNG from
pixels only, so no text, EXIF or timestamp chunk survives. Requires Pillow.
"""
import glob
import os
import sys

from PIL import Image

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PATTERNS = ('docs/screenshots/*.png', 'docs/guides/user/images/*.png', 'docs/guides/admin/images/*.png', 'docs/images/readme/*.png')


def main():
    before = after = 0
    patterns = [os.path.join(d, '*.png') for d in sys.argv[1:]] or PATTERNS
    for pattern in patterns:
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
