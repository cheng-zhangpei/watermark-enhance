"""Reference-assisted image watermark prototype for captured screens."""

from __future__ import annotations

import argparse
from dataclasses import asdict, dataclass
import hashlib
import hmac
import json
import math
import os
from pathlib import Path
import sys

import cv2 as cv
import numpy as np


MIN_SCORE = 0.08
MIN_MARGIN = 0.035
MIN_PIXELS = 18_000
MIN_REFERENCE_SIDE = 256
MAX_CANDIDATES = 256


def validate_source_id(source_id):
    if (not isinstance(source_id, str) or not source_id or source_id != source_id.strip()
            or len(source_id.encode("utf-8")) > 256 or len(source_id.splitlines()) != 1):
        raise ValueError("source ID must be one line with 1–256 UTF-8 bytes and no surrounding whitespace")


def read_image(path):
    # imdecode also handles Unicode paths on Windows.
    image = cv.imdecode(np.frombuffer(Path(path).read_bytes(), dtype=np.uint8), cv.IMREAD_COLOR)
    if image is None:
        raise ValueError(f"cannot decode image: {path}")
    return image


def write_png(path, image):
    if Path(path).suffix.lower() != ".png":
        raise ValueError("the embedded image must be saved as PNG")
    success, encoded = cv.imencode(".png", image)
    if not success:
        raise ValueError(f"cannot encode image: {path}")
    Path(path).write_bytes(encoded.tobytes())


def gray(image):
    return cv.cvtColor(image, cv.COLOR_BGR2GRAY).astype(np.float32)


def blur(image, sigma):
    return cv.GaussianBlur(image, (0, 0), sigma, borderType=cv.BORDER_REFLECT101)


def band(image):
    return blur(image, 1.0) - blur(image, 5.0)


class Reference:
    def __init__(self, image):
        if image.dtype != np.uint8 or image.ndim != 3 or image.shape[2] != 3:
            raise ValueError("reference must be a 3-channel uint8 BGR image")
        self.image = image
        self.height, self.width = image.shape[:2]
        if min(self.height, self.width) < MIN_REFERENCE_SIDE:
            raise ValueError(f"reference must be at least {MIN_REFERENCE_SIDE} px on each side")
        self.grey = gray(image)
        highpass = self.grey - blur(self.grey, 3)
        contrast = np.sqrt(blur(highpass ** 2, 5))
        # Lower perturbations in smooth areas. Keep a nonzero floor so flat
        # regions may still contribute when geometry comes from elsewhere.
        self.masking = (0.60 + 0.65 * np.clip(contrast / 22, 0, 1)).astype(np.float32)
        self.fingerprint = hashlib.sha256(
            self.width.to_bytes(4, "big") + self.height.to_bytes(4, "big") + image.tobytes()
        ).digest()

    def pattern(self, key, source_id):
        validate_source_id(source_id)
        seed = hmac.digest(key, b"IDV-photo-v1\0" + self.fingerprint + source_id.encode("utf-8"), "sha256")
        rng = np.random.Generator(np.random.PCG64(int.from_bytes(seed[:16], "big")))
        # Interpolated random cells retain energy after the image is optically
        # resampled. The bandpass removes the broad, more visible components.
        shape = (math.ceil(self.height / 4), math.ceil(self.width / 4))
        grid = rng.integers(0, 2, shape, dtype=np.int32).astype(np.float32) * 2 - 1
        noise = cv.resize(grid, (self.width, self.height), interpolation=cv.INTER_CUBIC)
        noise = blur(noise, 0.55) - blur(noise, 5)
        noise /= max(float(noise.std()), 1e-6)
        return noise * self.masking

    def embed(self, key, source_id, strength=3):
        if not 0 < strength <= 16:
            raise ValueError("strength must be greater than 0 and at most 16")
        delta = strength * self.pattern(key, source_id)
        return np.clip(np.rint(self.image.astype(np.float32) + delta[..., None]), 0, 255).astype(np.uint8)


class RegistrationError(Exception):
    pass


def fit_homography(reference, photo):
    """Find a photo-to-reference homography with local features and RANSAC."""
    sift = cv.SIFT_create(nfeatures=4200, contrastThreshold=0.02)
    ref_kp, ref_desc = sift.detectAndCompute(reference.grey.astype(np.uint8), None)
    photo_gray = cv.cvtColor(photo, cv.COLOR_BGR2GRAY)
    photo_kp, photo_desc = sift.detectAndCompute(photo_gray, None)
    if ref_desc is None or photo_desc is None or min(len(ref_desc), len(photo_desc)) < 12:
        raise RegistrationError("too few repeatable image features")

    def match(source, target):
        neighbours = cv.BFMatcher(cv.NORM_L2).knnMatch(source, target, k=2)
        return {pair[0].queryIdx: pair[0].trainIdx for pair in neighbours
                if len(pair) == 2 and pair[0].distance < 0.76 * pair[1].distance}

    forward, reverse = match(photo_desc, ref_desc), match(ref_desc, photo_desc)
    mutual = [(p, r) for p, r in forward.items() if reverse.get(r) == p]
    if len(mutual) < 12:
        raise RegistrationError("too few mutual feature matches")
    photo_points = np.float32([photo_kp[p].pt for p, _ in mutual])
    ref_points = np.float32([ref_kp[r].pt for _, r in mutual])
    method = getattr(cv, "USAC_MAGSAC", cv.RANSAC)
    transform, inliers = cv.findHomography(photo_points, ref_points, method, 2.5)
    count = int(inliers.sum()) if inliers is not None else 0
    if transform is None or count < 12 or count / len(mutual) < 0.40:
        raise RegistrationError("homography does not have enough inliers")
    selected = inliers.ravel().astype(bool)
    ref_hull = cv.convexHull(ref_points[selected])
    photo_hull = cv.convexHull(photo_points[selected])
    if cv.contourArea(ref_hull) < 1_200 or cv.contourArea(photo_hull) < 1_000:
        raise RegistrationError("matches are too concentrated")
    trusted = np.zeros((reference.height, reference.width), dtype=np.uint8)
    cv.fillConvexPoly(trusted, np.rint(ref_hull[:, 0]).astype(np.int32), 255)
    trusted = cv.dilate(trusted, cv.getStructuringElement(cv.MORPH_ELLIPSE, (81, 81)))
    projected = cv.perspectiveTransform(photo_points[selected, None, :], transform)[:, 0]
    error = np.linalg.norm(projected - ref_points[selected], axis=1)
    return transform, trusted, count, float(np.median(error))


def known_homography(reference, photo, points):
    """Use visible TL, TR, BR, BL reference corners supplied in photo pixels."""
    if not isinstance(points, list) or len(points) != 4:
        raise ValueError("corners must be [[TL_x,TL_y],[TR_x,TR_y],[BR_x,BR_y],[BL_x,BL_y]]")
    corners = np.asarray(points, dtype=np.float32)
    if corners.shape != (4, 2) or not np.isfinite(corners).all():
        raise ValueError("each of the four corners must contain two finite coordinates")
    in_bounds = ((corners[:, 0] >= 0) & (corners[:, 0] < photo.shape[1]) &
                 (corners[:, 1] >= 0) & (corners[:, 1] < photo.shape[0]))
    if not in_bounds.all() or not cv.isContourConvex(corners) or cv.contourArea(corners, oriented=True) < 1000:
        raise ValueError("corners must be visible, consistently ordered and form a sufficiently large quadrilateral")
    target = np.float32([[0, 0], [reference.width - 1, 0], [reference.width - 1, reference.height - 1], [0, reference.height - 1]])
    transform = cv.getPerspectiveTransform(corners, target)
    return transform, np.full((reference.height, reference.width), 255, dtype=np.uint8), 0, None


def residual(reference, photo_gray):
    """Remove the host image and some local exposure, blur and offset differences."""
    ref_fine = blur(reference.grey, 1.0)
    ref_mid = blur(reference.grey, 2.6)
    ref_coarse = blur(reference.grey, 5.0)
    first, second = ref_fine - ref_mid, ref_mid - ref_coarse
    gx = cv.Sobel(ref_fine - ref_coarse, cv.CV_32F, 1, 0, ksize=3) / 8
    gy = cv.Sobel(ref_fine - ref_coarse, cv.CV_32F, 0, 1, ksize=3) / 8
    host = np.stack((first, second, gx, gy), axis=2)
    target = band(photo_gray)
    # Estimate blur and first-order subpixel shift terms from local tiles. Fit
    # on a sub-grid to avoid expensive full-resolution least squares.
    remaining = target.copy()
    for y in range(0, reference.height, 80):
        for x in range(0, reference.width, 80):
            area = (slice(y, y + 80), slice(x, x + 80))
            h = host[area]
            t = target[area]
            design = h[::3, ::3].reshape(-1, 4)
            coeff = np.linalg.solve(design.T @ design + np.diag([30., 30., 80., 80.]),
                                    design.T @ t[::3, ::3].ravel()).astype(np.float32)
            remaining[area] -= np.sum(h * np.clip(coeff, [-1, -1, -1.5, -1.5], [3, 3, 1.5, 1.5]), axis=2)
    local_energy = np.sqrt(blur(np.minimum(remaining ** 2, 64 ** 2), 5))
    host_energy = np.sqrt(blur((first + second) ** 2, 4))
    weights = 1 / (2 + local_energy + 0.27 * host_energy)
    return remaining, weights


@dataclass
class Decision:
    status: str = "rejected"
    source_id: str | None = None
    reason: str = ""
    registration: str = "features"
    best_score: float | None = None
    margin: float | None = None
    visible_fraction: float = 0.0
    inliers: int = 0
    median_reprojection_error: float | None = None


def identify(reference, photo, key, candidates, corners=None, cache=None):
    candidates = list(dict.fromkeys(candidates))
    if not candidates or len(candidates) > MAX_CANDIDATES:
        raise ValueError(f"provide 1–{MAX_CANDIDATES} distinct candidate source IDs")
    for source_id in candidates:
        validate_source_id(source_id)
    if photo.dtype != np.uint8 or photo.ndim != 3 or photo.shape[2] != 3:
        raise ValueError("photo must be a 3-channel uint8 BGR image")
    output = Decision(registration="corners" if corners is not None else "features")
    try:
        if corners is not None:
            transform, trust, count, error = known_homography(reference, photo, corners)
        else:
            transform, trust, count, error = fit_homography(reference, photo)
    except RegistrationError as exc:
        output.reason = str(exc)
        return output
    output.inliers, output.median_reprojection_error = count, error
    dims = (reference.width, reference.height)
    visible = cv.warpPerspective(np.full(photo.shape[:2], 255, dtype=np.uint8), transform, dims,
                                 flags=cv.INTER_NEAREST, borderMode=cv.BORDER_CONSTANT)
    visible = cv.erode(visible, np.ones((25, 25), dtype=np.uint8), borderType=cv.BORDER_CONSTANT, borderValue=0)
    region = (visible > 0) & (trust > 0)
    usable = np.count_nonzero(region)
    output.visible_fraction = float(usable / region.size)
    if usable < MIN_PIXELS:
        output.reason = "too few usable reference pixels"
        return output
    aligned = cv.warpPerspective(gray(photo), transform, dims, flags=cv.INTER_LINEAR)
    remaining, weight_map = residual(reference, aligned)
    # Sample a fixed 2 px grid inside the usable region. Apply the identical
    # detection band to candidate patterns and normalize their amplitudes.
    inside = region[::2, ::2]
    weights = weight_map[::2, ::2][inside]
    values = remaining[::2, ::2][inside]
    average = float(np.average(values, weights=weights))
    values = values - average
    weighted_values = weights * values
    energy = float(np.dot(weighted_values, values))
    if energy <= 1e-6:
        output.reason = "no measurable residual"
        return output
    scores = []
    for source_id in candidates:
        cache_key = (reference.fingerprint, key, source_id)
        if cache is not None and cache_key in cache:
            expected = cache[cache_key]
        else:
            expected = band(reference.pattern(key, source_id))[::2, ::2].copy()
            if cache is not None:
                cache[cache_key] = expected
        pattern = expected[inside]
        pattern -= np.average(pattern, weights=weights)
        denom = float(np.dot(weights * pattern, pattern))
        score = float(np.dot(weighted_values, pattern) / math.sqrt(energy * denom)) if denom else 0.0
        scores.append((score, source_id))
    scores.sort(reverse=True)
    best, source_id = scores[0]
    margin = best - scores[1][0] if len(scores) > 1 else None
    output.best_score, output.margin = best, margin
    if best < MIN_SCORE:
        output.reason = "watermark correlation below threshold"
    elif margin is not None and margin < MIN_MARGIN:
        output.reason = "top candidates too close"
    else:
        output.status, output.source_id = "identified", source_id
    return output


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    embed = sub.add_parser("embed", help="generate a watermarked PNG from a clean original")
    embed.add_argument("original")
    embed.add_argument("output")
    embed.add_argument("--id", required=True, dest="source_id")
    embed.add_argument("--strength", type=float, default=3)
    extract = sub.add_parser("identify", help="identify a source against the original and candidate list")
    extract.add_argument("original")
    extract.add_argument("photo")
    extract.add_argument("--candidates", required=True, help="UTF-8 text file with one candidate source ID per line")
    extract.add_argument("--corners", help="JSON coordinates of the four visible reference corners (TL, TR, BR, BL)")
    args = parser.parse_args(argv)
    try:
        key = bytes.fromhex(os.environ.get("IDV_PHOTO_WATERMARK_KEY", ""))
        if len(key) != 32:
            raise ValueError("set IDV_PHOTO_WATERMARK_KEY to a 32-byte hex secret")
        cv.setNumThreads(2)
        reference = Reference(read_image(args.original))
        if args.action == "embed":
            original, destination = Path(args.original), Path(args.output)
            if (destination.resolve() == original.resolve()
                    or (destination.exists() and destination.samefile(original))):
                raise ValueError("the output must differ from the original; preserve the unmarked reference")
            write_png(destination, reference.embed(key, args.source_id, args.strength))
        else:
            ids = [line.strip() for line in Path(args.candidates).read_text(encoding="utf-8-sig").splitlines() if line.strip()]
            corners = json.loads(args.corners) if args.corners is not None else None
            result = identify(reference, read_image(args.photo), key, ids, corners=corners)
            print(json.dumps(asdict(result), ensure_ascii=False))
            return 0 if result.status == "identified" else 1
    except (ValueError, OSError, cv.error) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
