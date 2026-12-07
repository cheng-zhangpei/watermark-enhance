"""Generate the X11 desktop watermark and identify it in a capture."""

import hashlib
import hmac
import math
import os
from pathlib import Path
import sys

import cv2 as cv
import numpy as np

from photo_watermark import (Decision, MAX_CANDIDATES, MIN_MARGIN, MIN_PIXELS, MIN_SCORE,
                             Reference, RegistrationError, band, blur, fit_homography, gray,
                             known_homography, read_image, residual, validate_source_id)


def dimensions(width, height):
    if min(width, height) < 256 or max(width, height) > 8192 or width * height > 16_777_216:
        raise ValueError("unsupported desktop dimensions")
    return width, height


def key_from_env():
    try:
        key = bytes.fromhex(os.environ.get("IDV_PHOTO_WATERMARK_KEY", ""))
    except ValueError:
        key = b""
    if len(key) != 32:
        raise ValueError("set IDV_PHOTO_WATERMARK_KEY to a 32-byte hex secret")
    return key


def pattern(width, height, key, source_id):
    validate_source_id(source_id)
    seed = hmac.digest(key, b"IDV-desktop-v1\0" + width.to_bytes(4, "big")
                       + height.to_bytes(4, "big") + source_id.encode(), hashlib.sha256)
    rng = np.random.Generator(np.random.PCG64(int.from_bytes(seed[:16], "big")))
    cells = rng.integers(0, 2, (math.ceil(height / 7), math.ceil(width / 7)), dtype=np.int32)
    noise = cv.resize(cells.astype(np.float32) * 2 - 1, (width, height), interpolation=cv.INTER_CUBIC)
    return blur(noise, 0.85) - blur(noise, 7)


def overlay(width, height, key, source_id, strength):
    if not 0 < strength <= 8:
        raise ValueError("WATERMARK_DESKTOP_STRENGTH must be in (0, 8]")
    signal = pattern(*dimensions(width, height), key, source_id)
    # Source-over composition of premultiplied white/black produces a small
    # signed brightness change against both light and dark desktop content.
    alpha = np.rint(2 * strength * np.abs(signal)).astype(np.uint8)
    argb = np.empty((height, width, 4), dtype=np.uint8)
    argb[:, :, :3] = np.where(signal > 0, alpha, 0)[:, :, None]
    argb[:, :, 3] = alpha
    return argb


def extract(capture, candidates_path, reference_path=None, size=None, corners=None):
    cv.setNumThreads(2)
    key = key_from_env()
    lines = Path(candidates_path).read_text(encoding="utf-8-sig").splitlines()
    candidates = list(dict.fromkeys(line.strip() for line in lines if line.strip()))
    if not 1 <= len(candidates) <= MAX_CANDIDATES:
        raise ValueError(f"provide 1–{MAX_CANDIDATES} distinct candidate source IDs")
    for source_id in candidates:
        validate_source_id(source_id)
    if size is not None:
        size = tuple(int(side) for side in size.lower().split("x"))
        if len(size) != 2:
            raise ValueError("size must be WIDTHxHEIGHT")
        dimensions(*size)

    photo = read_image(capture)
    reference = Reference(read_image(reference_path)) if reference_path else None
    if reference is not None:
        reference_size = dimensions(reference.width, reference.height)
        if size is not None and size != reference_size:
            raise ValueError("size must match the clean desktop reference")
        size = reference_size
    if corners is not None and size is None:
        raise ValueError("provide --size or --reference when using --corners")
    width, height = dimensions(*(size or (photo.shape[1], photo.shape[0])))
    decision = Decision(registration="corners" if corners is not None else "features" if reference else "native")
    try:
        if corners is not None:
            transform, trusted, _, _ = known_homography(width, height, photo, corners)
        elif reference is not None:
            transform, trusted, decision.inliers, decision.median_reprojection_error = fit_homography(reference, photo)
        else:
            if photo.shape[:2] != (height, width):
                raise ValueError("capture dimensions differ from the desktop; provide --corners or --reference")
            transform = None
    except RegistrationError as exc:
        decision.reason = str(exc)
        return decision

    aligned = gray(photo)
    if transform is None:
        region = np.ones((height, width), dtype=bool)
    else:
        aligned = cv.warpPerspective(aligned, transform, (width, height), flags=cv.INTER_LINEAR)
        visible = cv.warpPerspective(np.full(photo.shape[:2], 255, np.uint8), transform, (width, height))
        region = (visible == 255) & (trusted != 0)
    region[:14] = region[-14:] = False
    region[:, :14] = region[:, -14:] = False
    decision.visible_fraction = float(region.mean())
    if np.count_nonzero(region) < MIN_PIXELS:
        decision.reason = "too few usable desktop pixels"
        return decision

    if reference is None:
        remaining = band(aligned)
        weights = 1 / (2 + blur(remaining ** 2, 6))
    else:
        remaining, weights = residual(reference, aligned)
    inside = region[::2, ::2]
    values = remaining[::2, ::2][inside]
    weight = weights[::2, ::2][inside]
    values -= np.average(values, weights=weight)
    weighted = weight * values
    energy = float(np.dot(weighted, values))
    if energy <= 1e-6:
        decision.reason = "no measurable desktop signal"
        return decision

    scores = []
    for source_id in candidates:
        expected = band(pattern(width, height, key, source_id))[::2, ::2][inside]
        expected -= np.average(expected, weights=weight)
        expected_energy = float(np.dot(weight * expected, expected))
        score = float(np.dot(weighted, expected) / math.sqrt(energy * expected_energy))
        scores.append((score, source_id))
    scores.sort(reverse=True)
    decision.best_score, winner = scores[0]
    decision.margin = scores[0][0] - scores[1][0] if len(scores) > 1 else None
    if decision.best_score < MIN_SCORE:
        decision.reason = "watermark correlation below threshold"
    elif decision.margin is not None and decision.margin < MIN_MARGIN:
        decision.reason = "top candidates too close"
    else:
        decision.status, decision.source_id = "identified", winner
    return decision


if __name__ == "__main__":
    try:
        width, height = map(int, sys.argv[1:])
        cv.setNumThreads(2)
        pixels = overlay(width, height, key_from_env(), os.environ["WATERMARK_DESKTOP_ID"],
                         float(os.environ.get("WATERMARK_DESKTOP_STRENGTH", "1")))
        sys.stdout.buffer.write(pixels.tobytes())
    except (ValueError, KeyError, OSError, cv.error) as exc:
        sys.exit(str(exc))
