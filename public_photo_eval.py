"""Independently simulate screen capture on three public-domain sample photos."""

import argparse
from dataclasses import asdict
import hashlib
from io import BytesIO
import json
from pathlib import Path

import cv2 as cv
import numpy as np
from PIL import Image, ImageEnhance, ImageFilter

from photo_watermark import Reference, identify, read_image


SAMPLES = ("astronaut.png", "hubble_deep_field.jpg", "rocket.jpg")
CASES = {
    # Original-image crop (normalized LTRB), capture scale, blur radius, JPEG quality.
    "mild": ((0, 0, 1, 1), 0.90, 0.65, 86),
    "partial": ((0.15, 0.12, 0.84, 0.78), 0.78, 0.85, 76),
    "severe": ((0.47, 0.04, 0.96, 0.51), 0.62, 1.45, 58),
}


def simulate_capture(bgr, case):
    bounds, scale, blur, quality = CASES[case]
    image = Image.fromarray(cv.cvtColor(bgr, cv.COLOR_BGR2RGB))
    width, height = image.size
    box = tuple(round(fraction * length) for fraction, length in zip(bounds, (width, height, width, height)))
    photo = image.crop(box)
    width, height = photo.size
    matrix = (1.07, 0.13, -0.07 * width, 0.055, 1.10, -0.04 * height, 0.13 / width, 0.05 / height)
    photo = photo.transform((width, height), Image.Transform.PERSPECTIVE, matrix,
                            Image.Resampling.BICUBIC, fillcolor=(42, 37, 35))
    photo = photo.resize((round(width * scale), round(height * scale)), Image.Resampling.LANCZOS)
    photo = ImageEnhance.Brightness(photo.filter(ImageFilter.GaussianBlur(blur))).enhance(0.94)
    red, green, blue = photo.split()
    photo = Image.merge("RGB", (red.point(lambda value: min(255, int(value * 1.08 + 3))),
                                green, blue.point(lambda value: int(value * 0.93))))
    encoded = BytesIO()
    photo.save(encoded, format="JPEG", quality=quality)
    return cv.imdecode(np.frombuffer(encoded.getvalue(), dtype=np.uint8), cv.IMREAD_COLOR)


def outcome(expected, decision):
    if decision.status != "identified":
        return "correct_rejection" if expected is None else "rejected_watermark"
    if expected is None:
        return "false_positive"
    return "correct_id" if decision.source_id == expected else "wrong_id"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("images", type=Path, help="directory with astronaut.png, hubble_deep_field.jpg and rocket.jpg")
    parser.add_argument("--strength", type=float, default=3, help="embedding strength (default: 3)")
    parser.add_argument("--json", type=Path, help="save the per-image report")
    args = parser.parse_args()
    cv.setNumThreads(2)
    cv.setRNGSeed(20261130)
    test_key = hashlib.sha256(b"idv-public-photos-heldout-v1").digest()
    candidates = [f"issued-{index:02}" for index in range(16)]
    rows, images = [], []
    for name, index in zip(SAMPLES, (3, 7, 11)):
        path = args.images / name
        image = read_image(path)
        reference = Reference(image)
        source_id = candidates[index]
        marked = reference.embed(test_key, source_id, strength=args.strength)
        images.append({"image": name, "sha256": hashlib.sha256(path.read_bytes()).hexdigest(),
                       "psnr_db": float(cv.PSNR(image, marked))})
        cache = {}
        for case in CASES:
            for expected, source in ((source_id, marked), (None, image)):
                decision = identify(reference, simulate_capture(source, case), test_key, candidates, cache=cache)
                rows.append({"image": name, "case": case, "expected": expected,
                             "outcome": outcome(expected, decision), **asdict(decision)})
    categories = ("correct_id", "rejected_watermark", "wrong_id", "correct_rejection", "false_positive")
    summary = {case: {category: sum(row["case"] == case and row["outcome"] == category for row in rows)
                      for category in categories} for case in CASES}
    print(json.dumps(summary, indent=2))
    if args.json:
        report = {"strength": args.strength, "summary": summary, "inputs": images, "cases": rows}
        args.json.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
