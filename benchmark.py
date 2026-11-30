"""Run a deterministic simulation of capturing a watermarked screen."""

from __future__ import annotations

import argparse
from dataclasses import asdict
import hashlib
import json
import math
from pathlib import Path
import platform

import cv2 as cv
import numpy as np
from PIL import Image, ImageDraw, ImageFont, __version__ as pillow_version

from photo_watermark import MIN_MARGIN, MIN_PIXELS, MIN_SCORE, Reference, identify, write_png


WIDTH, HEIGHT = 960, 720
SEED = 20261130
KEY = hashlib.sha256(b"photo-watermark fixture key, not a deployment secret").digest()
WRONG_KEY = hashlib.sha256(b"wrong fixture key").digest()
CASES = ("dashboard", "document", "night", "color", "map", "chart", "sparse", "flat")
CANDIDATES = [f"source-{i:03d}" for i in range(32)]


def fixture(name, rng):
    if name == "flat":
        return np.full((HEIGHT, WIDTH, 3), 154, dtype=np.uint8)
    image = Image.new("RGB", (WIDTH, HEIGHT), "#f3f5f8")
    draw = ImageDraw.Draw(image)
    font = ImageFont.load_default
    if name == "sparse":
        for x, y, line in [(68, 56, "IDV"), (388, 356, "Report"), (784, 634, "2026-11")]:
            draw.text((x, y), line, font=font(size=26), fill="#55606e")
    elif name in {"dashboard", "document", "chart"}:
        bg, accent, fg = {"dashboard": ("#173862", "#3293ad", "#112841"),
                          "document": ("#3d4d55", "#ac4837", "#252c31"),
                          "chart": ("#29253b", "#b7559e", "#1c1b2c")}[name]
        draw.rectangle((0, 0, WIDTH, 96), fill=bg)
        draw.text((37, 29), f"{name.upper()}  •  IDV Demo", font=font(size=34), fill="white")
        if name == "document":
            draw.rectangle((112, 108, 848, 705), fill="white", outline="#d3d8db", width=3)
            words = ["edge", "process", "report", "review", "sample", "data", "status", "test", "after", "figure",
                     "workspace", "result", "watermark", "method", "position"]
            for pos in range(30):
                y = 143 + pos * 17
                line = " ".join(rng.choice(words, size=int(rng.integers(5, 12))))
                draw.text((142, y), line, fill=fg if pos % 7 else accent, font=font(size=13))
            draw.rectangle((185, 681, 796, 682), fill=accent)
        else:
            for i, (x, y) in enumerate([(28, 122), (488, 122), (28, 414), (488, 414)]):
                draw.rounded_rectangle((x, y, x + 439, y + 257), 12, fill="white", outline="#cad4de", width=2)
                draw.text((x + 17, y + 12), f"Panel {i+1}  {rng.integers(80, 300)}", font=font(size=19), fill=fg)
                for h in range(4):
                    yy = y + 67 + h * 42
                    draw.line((x + 48, yy, x + 410, yy), fill="#d9dee6")
                    draw.text((x + 12, yy - 7), str((4-h)*35+i), font=font(size=11), fill=fg)
                if (i + (name == "chart")) % 2:
                    for n, value in enumerate(rng.integers(12, 135, size=13)):
                        xx = x + 54 + n * 25
                        draw.rectangle((xx, y + 213 - int(value), xx + 14, y + 212), fill=accent if n % 3 else bg)
                else:
                    points = [(x + 52 + n * 24, y + int(value)) for n, value in enumerate(rng.integers(88, 194, size=15))]
                    draw.line(points, fill=accent, width=3)
                    for xx, yy in points:
                        draw.ellipse((xx - 4, yy - 4, xx + 4, yy + 4), fill=bg)
    else:
        palette = {
            "night": ("#0e1831", "#183e58", "#404678", "#2f6e72", "#efab6b"),
            "map": ("#dce5c7", "#97ad76", "#b8c4a2", "#7cabc0", "#ede7ce"),
            "color": ("#5e3669", "#e18475", "#367c9f", "#cead62", "#4c8f7d"),
        }[name]
        draw.rectangle((0, 0, WIDTH, HEIGHT), fill=palette[0])
        for _ in range(105):
            x, y = (int(value) for value in rng.integers(-80, [WIDTH, HEIGHT]))
            w, h = (int(value) for value in rng.integers(15, 210, size=2))
            color = palette[int(rng.integers(0, len(palette)))]
            if name == "map":
                draw.polygon(((x, y), (x + w, y + 13), (x + w - 27, y + h), (x + 5, y + h - 22)), fill=color)
            else:
                draw.ellipse((x, y, x + w, y + h), fill=color)
        for t in range(36):
            x, y = (int(value) for value in rng.integers(12, [WIDTH-100, HEIGHT-14]))
            color = palette[(t + 2) % len(palette)]
            draw.text((x, y), f"{name[:2]} • {rng.integers(0, 999)}", fill=color, font=font(size=14))
    return cv.cvtColor(np.asarray(image), cv.COLOR_RGB2BGR)


def photograph(image, rng, profile="medium", crop=None):
    """Model a single planar display-to-camera transfer with known true corners."""
    height, width = image.shape[:2]
    if profile == "raw":
        return image.copy(), [[0, 0], [width-1, 0], [width-1, height-1], [0, height-1]]
    if profile == "crop":
        x, y, w, h = crop
        return image[y:y+h, x:x+w].copy(), None
    strength = {
        "mild": dict(scale=.88, project=.032, angle=3, blur=.50, noise=.7, moire=.9, jpeg=88, gamma=1.08),
        "medium": dict(scale=.75, project=.070, angle=8, blur=.78, noise=1.4, moire=2.3, jpeg=72, gamma=1.17),
        "strong": dict(scale=.59, project=.097, angle=13, blur=1.0, noise=2.6, moire=4.0, jpeg=54, gamma=1.31),
    }[profile]
    canvas = (1140, 930)
    corners = np.float32([[0, 0], [width - 1, 0], [width - 1, height - 1], [0, height - 1]])
    center = corners.mean(axis=0)
    ang = math.radians(rng.uniform(-strength["angle"], strength["angle"]))
    rot = np.array([[math.cos(ang), -math.sin(ang)], [math.sin(ang), math.cos(ang)]], dtype=np.float32)
    photographed_corners = (corners - center) @ rot * strength["scale"] + np.array(canvas, dtype=np.float32) / 2
    photographed_corners += np.float32(rng.uniform(-strength["project"], strength["project"], (4, 2))) * center
    transform = cv.getPerspectiveTransform(corners, photographed_corners)
    captured = cv.warpPerspective(image, transform, canvas, flags=cv.INTER_LINEAR,
                                  borderMode=cv.BORDER_CONSTANT, borderValue=(31, 27, 25))
    image = cv.GaussianBlur(captured.astype(np.float32), (0, 0), strength["blur"])
    yy, xx = np.indices(captured.shape[:2], dtype=np.float32)
    xn, yn = xx / canvas[0] - 0.5, yy / canvas[1] - 0.5
    lit = 1 + 0.35 * xn - 0.22 * yn - 0.33 * (xn ** 2 + yn ** 2)
    color_gains = rng.uniform(.89, 1.10, 3).astype(np.float32)
    image = (image / 255.0) ** strength["gamma"] * (244 * lit[..., None] * color_gains)
    frequency = rng.uniform(.16, .34)
    phase = rng.uniform(0, 2 * np.pi)
    stripes = strength["moire"] * np.sin((xx * frequency + yy * .08) * 2 * np.pi + phase)
    stripe_chroma = strength["moire"] * .6 * np.cos((xx * .11 - yy * (frequency - 0.03)) * 2 * np.pi - phase)
    image += stripes[..., None] + stripe_chroma[..., None] * np.float32([1, -.2, -.8])
    image += np.float32(rng.normal(0, strength["noise"], image.shape)) + 4
    image = np.clip(np.rint(image), 0, 255).astype(np.uint8)
    _, compressed = cv.imencode(".jpg", image, [cv.IMWRITE_JPEG_QUALITY, strength["jpeg"]])
    photo = cv.imdecode(compressed, cv.IMREAD_COLOR)
    if crop:
        x, y, width, height = crop
        center_ref = np.float32([[[x + width / 2, y + height / 2]]])
        center_photo = cv.perspectiveTransform(center_ref, transform).ravel()
        pw, ph = int(width * strength["scale"]), int(height * strength["scale"])
        x0 = max(0, min(canvas[0] - pw, int(center_photo[0] - pw / 2)))
        y0 = max(0, min(canvas[1] - ph, int(center_photo[1] - ph / 2)))
        return photo[y0:y0+ph, x0:x0+pw].copy(), None
    return photo, photographed_corners.tolist()


def comparison(original, marked):
    delta = marked.astype(np.int16) - original.astype(np.int16)
    squared_error = float(np.mean(delta.astype(np.float32) ** 2))
    return {
        "psnr_db": 10 * math.log10(255 ** 2 / squared_error),
        "abs_diff_p95": float(np.percentile(np.abs(delta), 95)),
        "abs_diff_max": int(np.abs(delta).max()),
        "changed_rgb_values_pct": float(np.count_nonzero(delta) / delta.size * 100),
    }


def counts(rows):
    keys = ("correct", "rejected", "incorrect", "false_positive")
    return {key: sum(row["outcome"] == key for row in rows) for key in keys} | {"n": len(rows)}


def run(out, examples=None, strength=3):
    cv.setNumThreads(2)
    cv.setRNGSeed(SEED)
    records, quality = [], []
    tests = [
        ("raw", "raw", None, False),
        ("crop_center", "crop", (265, 195, 430, 325), False),
        ("crop_corner", "crop", (12, 15, 350, 290), False),
        ("crop_small", "crop", (410, 322, 210, 180), False),
        ("mild_full", "mild", None, False),
        ("medium_full", "medium", None, False),
        ("medium_crop_center", "medium", (264, 193, 430, 325), False),
        ("medium_crop_corner", "medium", (20, 18, 385, 312), False),
        ("strong_full", "strong", None, False),
        ("strong_crop", "strong", (285, 183, 385, 312), False),
        ("medium_manual_corners", "medium", None, True),
    ]
    mixed_tests = 2
    references = [Reference(fixture(name, np.random.default_rng(SEED + scene))) for scene, name in enumerate(CASES)]
    wrong_reference = references[CASES.index("map")]
    if examples:
        examples.mkdir(parents=True, exist_ok=True)
    for scene, (name, ref) in enumerate(zip(CASES, references)):
        source = CANDIDATES[(scene * 7 + 5) % len(CANDIDATES)]
        marked = ref.embed(KEY, source, strength)
        quality.append({"image": name, **comparison(ref.image, marked)})
        cache = {}
        if examples and scene in {0, 1, 3, 7}:
            write_png(examples / f"{name}-original.png", ref.image)
            write_png(examples / f"{name}-marked.png", marked)

        def check(label, photo, expected=source, *, known=None, candidates=CANDIDATES, key=KEY, reference=ref):
            result = identify(reference, photo, key, candidates, corners=known, cache=cache)
            outcome = ("rejected" if result.status == "rejected" else ("false_positive" if expected is None
                       else ("correct" if result.source_id == expected else "incorrect")))
            records.append({"image": name, "case": label, "expected_id": expected,
                            "outcome": outcome, "photo_shape": list(photo.shape[:2]), **asdict(result)})

        for j, (label, profile, crop, known) in enumerate(tests):
            # Two independent camera settings per profile; raw/crop geometry
            # is deterministic, and needs only one sample each.
            repeats = 1 if profile in {"raw", "crop"} else mixed_tests
            for take in range(repeats):
                rng = np.random.default_rng(SEED + 100 * scene + 3 * j + take)
                photo, corners = photograph(marked, rng, profile, crop)
                check(label, photo, known=corners if known else None)
                if examples and take == 0 and scene in {0, 1, 3, 7} and label in {"medium_full", "medium_crop_center", "strong_crop"}:
                    write_png(examples / f"{name}-{label}.png", photo)
        # Distorted unmarked pictures use different seeds than positives.
        for profile in ["raw", "medium", "strong"]:
            rng = np.random.default_rng(SEED + 2200 + scene + 30 * ["raw", "medium", "strong"].index(profile))
            unmarked, corners = photograph(ref.image, rng, profile)
            check(f"negative_unmarked_{profile}", unmarked, expected=None)
            if profile == "medium":
                check("negative_unmarked_medium_corners", unmarked, expected=None, known=corners)
        photo, _ = photograph(marked, np.random.default_rng(SEED + 3100 + scene), "medium")
        check("negative_wrong_key", photo, expected=None, key=WRONG_KEY)
        check("negative_missing_id", photo, expected=None, candidates=[x for x in CANDIDATES if x != source])
        if wrong_reference is not ref:
            check("negative_wrong_reference", photo, expected=None, reference=wrong_reference)

    overall = {
        "schema_version": 1, "seed": SEED, "python": platform.python_version(),
        "opencv": cv.__version__, "numpy": np.__version__, "pillow": pillow_version,
        "reference_size": [WIDTH, HEIGHT], "strength": strength, "candidate_count": len(CANDIDATES),
        "thresholds": {"min_score": MIN_SCORE, "min_margin": MIN_MARGIN, "min_pixels": MIN_PIXELS},
        "positives": counts([row for row in records if row["expected_id"] is not None]),
        "negatives": counts([row for row in records if row["expected_id"] is None]),
        "by_case": {case: counts([row for row in records if row["case"] == case])
                    for case in dict.fromkeys(row["case"] for row in records)},
        "image_quality": quality,
        "rows": records,
    }
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(overall, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({k: overall[k] for k in ("positives", "negatives", "by_case")}, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=Path(__file__).with_name("benchmark_results.json"))
    parser.add_argument("--examples", type=Path, help="optional directory for example images and simulated captures")
    parser.add_argument("--strength", type=float, default=3)
    args = parser.parse_args()
    run(args.output, args.examples, args.strength)
