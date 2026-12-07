"""Python CLI for the Go-managed image service."""

import argparse
from dataclasses import asdict
import http.client
import json
import os
from pathlib import Path
import sys


MAX_MESSAGE = 64 * 1024


def absolute(value):
    return str(Path(value).expanduser().resolve())


def corners(value):
    try:
        return json.loads(value)
    except ValueError as exc:
        raise argparse.ArgumentTypeError("corners must be JSON") from exc


def image_request(action, payload):
    override = os.environ.get("WATERMARK_RUNTIME_DIR")
    root = Path(override).resolve() if override else Path.home() / ".watermark-enhance" / "run"
    state = json.loads((root / "image.json").read_text(encoding="utf-8"))
    body = json.dumps({"action": action, "payload": payload}, allow_nan=False).encode("utf-8")
    if len(body) > MAX_MESSAGE:
        raise ValueError("request too large")
    connection = http.client.HTTPConnection("127.0.0.1", state["port"], timeout=120)
    try:
        headers = {"Authorization": "Bearer " + state["token"], "Content-Type": "application/json"}
        connection.request("POST", "/command", body, headers)
        response = connection.getresponse()
        data = response.read(MAX_MESSAGE + 1)
        if len(data) > MAX_MESSAGE:
            raise ValueError("response too large")
        return response.status, json.loads(data)
    finally:
        connection.close()


def image_main(argv=None):
    parser = argparse.ArgumentParser(prog="wm-image", description=__doc__)
    subparsers = parser.add_subparsers(dest="action", required=True)
    embed = subparsers.add_parser("embed")
    embed.add_argument("original", type=absolute)
    embed.add_argument("output", type=absolute)
    embed.add_argument("--id", dest="source_id", required=True)
    embed.add_argument("--strength", type=float, default=3)
    embed.add_argument("--protect-id", action="store_true", help="encrypt the source ID before embedding")
    extract = subparsers.add_parser("extract")
    extract.add_argument("original", type=absolute)
    extract.add_argument("capture", type=absolute)
    extract.add_argument("--candidates", type=absolute, required=True)
    extract.add_argument("--corners", type=corners, help="four visible original-image corners as JSON")
    desktop = subparsers.add_parser("desktop-extract", help="identify the X11 desktop watermark")
    desktop.add_argument("capture", type=absolute)
    desktop.add_argument("--candidates", dest="candidates_path", type=absolute, required=True)
    desktop.add_argument("--reference", dest="reference_path", type=absolute, help="clean desktop screenshot for photo alignment")
    desktop.add_argument("--size", help="desktop dimensions as WIDTHxHEIGHT")
    desktop.add_argument("--corners", type=corners, help="four visible desktop corners as JSON, in TL/TR/BR/BL order")
    payload = vars(parser.parse_args(argv))
    action = payload.pop("action")
    try:
        if action == "desktop-extract":
            from watermark_enhance.desktop import extract as extract_desktop

            code, response = 200, asdict(extract_desktop(**payload))
        else:
            code, response = image_request(action, payload)
    except (ValueError, OSError, TypeError, KeyError, http.client.HTTPException) as exc:
        print(json.dumps({"error": str(exc), "hint": "check wmctl status image"}), file=sys.stderr)
        return 2
    print(json.dumps(response), file=sys.stderr if code != 200 else sys.stdout)
    if code != 200:
        return 2
    return 1 if response.get("status") == "rejected" else 0


if __name__ == "__main__":
    raise SystemExit(image_main())
