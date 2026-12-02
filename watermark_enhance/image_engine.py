"""Run one image algorithm operation over stdin/stdout for the Go service."""

from dataclasses import asdict
import json
import os
from pathlib import Path
import sys

import cv2 as cv

from photo_watermark import Reference, identify, read_image, write_png


def handle(action, payload):
    try:
        key = bytes.fromhex(os.environ.get("IDV_PHOTO_WATERMARK_KEY", ""))
    except ValueError:
        key = b""
    if len(key) != 32:
        return {"code": "key_missing", "error": "set IDV_PHOTO_WATERMARK_KEY before starting the image service"}

    cv.setNumThreads(2)
    original = Path(payload["original"])
    reference = Reference(read_image(original))
    if action == "embed":
        output = Path(payload["output"])
        if output.resolve() == original.resolve() or (output.exists() and output.samefile(original)):
            raise ValueError("output must differ from the original")
        candidate = payload["source_id"]
        marked = reference.embed(key, candidate, payload["strength"])
        write_png(output, marked)
        return {"status": "embedded", "output": str(output), "candidate": candidate,
                "protected": payload.get("protect_id", False)}
    if action == "extract":
        lines = Path(payload["candidates"]).read_text(encoding="utf-8-sig").splitlines()
        candidates = [line.strip() for line in lines if line.strip()]
        return asdict(identify(reference, read_image(payload["capture"]), key, candidates, payload.get("corners")))
    raise ValueError("unknown image action")


def main():
    try:
        request = json.load(sys.stdin.buffer)
        result = handle(request["action"], request["payload"])
    except (KeyError, TypeError, ValueError, OSError, cv.error) as exc:
        result = {"code": "invalid_input", "error": str(exc)}
    print(json.dumps(result, allow_nan=False))


if __name__ == "__main__":
    main()
