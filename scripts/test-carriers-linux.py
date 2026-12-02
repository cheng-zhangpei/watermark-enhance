#!/usr/bin/env python3
"""Kylin integration checks for metadata watermarks; no image algorithm dependency."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unicodedata
import zipfile


ROOT = Path(__file__).resolve().parents[1]
BIN = ROOT / "bin"
OFFICE = {
    "docx": ("word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
             '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
             '<w:body><w:p><w:r><w:t>Reference content</w:t></w:r></w:p></w:body></w:document>'),
    "pptx": ("ppt/presentation.xml", "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml",
             '<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">'
             '<p:sldSz cx="9144000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>'),
    "xlsx": ("xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml",
             '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" '
             'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
             '<sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>'),
}
TEXT_OPEN = "\u2060\u2060\u2064\u2061\u2060"
TEXT_CLOSE = "\u2060\u2061\u2064\u2060\u2060"


def external(*args):
    return subprocess.check_output([str(arg) for arg in args], timeout=30)


def pdf_fixture(path):
    stream = b"BT /F1 12 Tf 12 120 Td (Reference content) Tj ET\n"
    items = [b"<< /Type /Catalog /Pages 2 0 R >>", b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
             b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 150] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
             f"<< /Length {len(stream)} >>\nstream\n".encode() + stream + b"endstream",
             b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"]
    data = bytearray(b"%PDF-1.4\n")
    offsets = []
    for index, item in enumerate(items, 1):
        offsets.append(len(data))
        data.extend(f"{index} 0 obj\n".encode() + item + b"\nendobj\n")
    start = len(data)
    data.extend(b"xref\n0 6\n0000000000 65535 f \n")
    data.extend(b"".join(f"{offset:010} 00000 n \n".encode() for offset in offsets))
    data.extend(f"trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n{start}\n%%EOF\n".encode())
    path.write_bytes(data)


def office_fixture(path, format_):
    part, kind, body = OFFICE[format_]
    types = ('<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
             '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
             f'<Override PartName="/{part}" ContentType="{kind}"/>')
    rel = '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
    office = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        if format_ == "xlsx":
            types += ('<Override PartName="/xl/worksheets/sheet1.xml" '
                      'ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>')
            archive.writestr("xl/_rels/workbook.xml.rels", rel + f'<Relationship Id="rId1" Type="{office}worksheet" '
                             'Target="worksheets/sheet1.xml"/></Relationships>')
            archive.writestr("xl/worksheets/sheet1.xml",
                             '<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">'
                             '<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Reference content</t></is>'
                             '</c></row></sheetData></worksheet>')
        archive.comment = b"fixture ZIP comment"
        archive.writestr("[Content_Types].xml", types + "</Types>")
        archive.writestr("_rels/.rels", rel + f'<Relationship Id="rId1" Type="{office}officeDocument" '
                         f'Target="{part}"/></Relationships>')
        archive.writestr(part, body)


def fixture(path, kind):
    if kind == "pdf":
        pdf_fixture(path)
    elif kind in OFFICE:
        office_fixture(path, kind)
    elif kind == "txt":
        path.write_bytes(b"\xef\xbb\xbf" + "原始正文\r\nReference content\r\n".encode())
    else:
        external("convert", "-size", "96x64", "gradient:#123456-#efd294", path)


def rendered(path, kind):
    if kind == "pdf":
        return external("pdftotext", path, "-")
    if kind in OFFICE:
        with zipfile.ZipFile(path) as archive:
            return [(name, archive.read(name)) for name in archive.namelist()]
    if kind == "txt":
        return path.read_bytes().split(TEXT_OPEN.encode(), 1)[0]
    return external("convert", path, "-depth", "8", "rgba:-")


def transform(source, output, kind):
    if kind == "pdf":
        external("pdftocairo", "-pdf", source, output)
        return "Poppler PDF re-export"
    if kind in OFFICE:
        with zipfile.ZipFile(source) as before, zipfile.ZipFile(output, "w", compression=zipfile.ZIP_DEFLATED) as after:
            for part in before.namelist():
                after.writestr(part, before.read(part))
        return "OOXML package rebuild without ZIP comment"
    if kind == "txt":
        plain = "".join(ch for ch in source.read_bytes().decode() if unicodedata.category(ch) != "Cf")
        output.write_text(plain, encoding="utf-8")
        return "remove Unicode format characters"
    external("convert", source, "-strip", "-quality", "70", output)
    return "ImageMagick re-encode with metadata stripped"


def mutate_text(source, output, change):
    data = source.read_bytes().decode()
    content, encoded = data.rsplit(TEXT_OPEN, 1)
    digits = [ord(ch) - 0x2061 for ch in encoded.removesuffix(TEXT_CLOSE)]
    marker = bytes(sum(value << (6 - j * 2) for j, value in enumerate(digits[i:i+4]))
                   for i in range(0, len(digits), 4))
    metadata = json.loads(marker)
    content = change(content, metadata)
    raw = json.dumps(metadata, separators=(",", ":")).encode()
    encoded = "".join(chr(0x2061 + (value >> shift & 3)) for value in raw for shift in (6, 4, 2, 0))
    output.write_bytes((content + TEXT_OPEN + encoded + TEXT_CLOSE).encode())


def run(work):
    outcomes = []
    env = dict(os.environ, WATERMARK_RUNTIME_DIR=str(work / "run"), WATERMARK_CRYPTO_KEY=external(BIN / "wm-crypto", "keygen").decode().strip())
    bad_env = dict(env, WATERMARK_RUNTIME_DIR=str(work / "wrong-key"), WATERMARK_CRYPTO_KEY=external(BIN / "wm-crypto", "keygen").decode().strip())

    def call(name, *args, code=0, under=env):
        proc = subprocess.run([str(BIN / name), *map(str, args)], env=under, capture_output=True, timeout=40)
        if proc.returncode != code:
            raise RuntimeError(f"{name} {args[0]}: expected {code}, got {proc.returncode}: {proc.stdout!r} {proc.stderr!r}")
        return json.loads(proc.stderr if code == 2 else proc.stdout)

    def save(round_, scenario, kind, outcome="pass", **details):
        outcomes.append(dict(round=round_, scenario=scenario, format=kind, outcome=outcome, **details))

    def verified(path, trace, receivers):
        chain = call("wm-flow", "extract", path)
        hops = chain["events"]
        assert chain["trace_id"] == trace and [step["to"] for step in hops] == receivers
        assert chain["head"] == hops[-1]["event_id"]
        assert all(parent["event_id"] == child["parent"] for parent, child in zip(hops, hops[1:]))
        return chain

    try:
        for runtime in (env, bad_env):
            for service in ("file", "flow"):
                assert call("wmctl", "start", service, under=runtime)["services"][0]["status"] == "running"
        marked_text = None
        for kind in ("pdf", "docx", "pptx", "xlsx", "txt", "png", "jpg"):
            source, issued, first, c, d, copied, rewritten = [work / f"{name}.{kind}" for name in ("original", "issued", "first", "C", "D", "copy", "rewritten")]
            fixture(source, kind)
            original = source.read_bytes()
            trace = f"source-{kind}"
            for tool in ("wm-file", "wm-flow"):
                assert call(tool, "extract", source, code=1)["status"] == "rejected"
            call("wm-file", "embed", "--id", trace, source, issued)
            assert call("wm-file", "extract", issued)["source_id"] == trace
            call("wm-flow", "embed", "--from", "A", "--to", "B", issued, first)
            c_issue = call("wm-flow", "embed", "--from", "B", "--to", "C", first, c)
            d_issue = call("wm-flow", "embed", "--from", "B", "--to", "D", first, d)
            c_chain, d_chain = verified(c, trace, ["B", "C"]), verified(d, trace, ["B", "D"])
            assert c_chain["events"][0] == d_chain["events"][0] and c_chain["head"] != d_chain["head"]
            assert c_chain["head"] == c_issue["event"]["event_id"] and d_chain["head"] == d_issue["event"]["event_id"]
            assert call("wm-file", "extract", c)["source_id"] == trace
            assert rendered(source, kind) == rendered(c, kind) and source.read_bytes() == original
            save("normal", "issuance_and_two_branches", kind)

            assert call("wm-file", "embed", "--id", trace, source, source, code=2)["code"] == "write_failed"
            assert call("wm-flow", "embed", "--from", "X", "--to", "C", first, rewritten, code=2)["code"] == "chain_mismatch"
            assert not rewritten.exists() and source.read_bytes() == original
            for tool in ("wm-file", "wm-flow"):
                assert call(tool, "extract", c, code=2, under=bad_env)["code"] == "verification_failed"
            save("validation", "wrong_key_wrong_sender_no_overwrite", kind)

            shutil.copyfile(c, copied)
            verified(copied, trace, ["B", "C"])
            assert call("wm-file", "extract", copied)["source_id"] == trace
            save("transform", "byte_copy", kind, outcome="preserved")
            method = transform(c, rewritten, kind)
            for tool in ("wm-file", "wm-flow"):
                assert call(tool, "extract", rewritten, code=1)["status"] == "rejected"
            save("transform", "rewrite", kind, outcome="lost", method=method)
            if kind == "txt":
                marked_text = c

        def flip(content, meta):
            token = meta["flow"][0]
            meta["flow"][0] = token[:8] + ("A" if token[8] != "A" else "B") + token[9:]
            return content

        def reverse(content, meta):
            meta["flow"].reverse()
            return content

        for scenario, change in (("changed_token", flip), ("reordered_hops", reverse)):
            bad = work / f"{scenario}.txt"
            mutate_text(marked_text, bad, change)
            assert call("wm-flow", "extract", bad, code=2)["code"] == "verification_failed"
            save("validation", scenario, "txt", outcome="rejected")

        def older(content, meta):
            meta["flow"].pop()
            return content

        rolled, transplanted = work / "older_prefix.txt", work / "transplanted.txt"
        mutate_text(marked_text, rolled, older)
        verified(rolled, "source-txt", ["B"])
        mutate_text(marked_text, transplanted, lambda content, meta: "An independent test document.\n")
        verified(transplanted, "source-txt", ["B", "C"])
        save("validation", "valid_older_prefix", "txt", outcome="accepted_limitation")
        save("validation", "metadata_not_bound_to_body", "txt", outcome="accepted_limitation")

        at = time.monotonic()
        current = work / "capacity.txt"
        current.write_text("Capacity test\n", encoding="utf-8")
        for index in range(32):
            dest = work / f"capacity-{index + 1}.txt"
            extra = ["--id", "capacity"] if index == 0 else []
            call("wm-flow", "embed", *extra, "--from", f"node-{index}", "--to", f"node-{index + 1}", current, dest)
            current = dest
        verified(current, "capacity", [f"node-{step}" for step in range(1, 33)])
        assert call("wm-flow", "embed", "--from", "node-32", "--to", "node-33", current, work / "capacity-over.txt", code=2)["code"] == "capacity"
        save("capacity", "32_hops_33rd_rejected", "txt", elapsed_seconds=round(time.monotonic() - at, 2))
        return outcomes
    finally:
        for runtime in (bad_env, env):
            call("wmctl", "stop", under=runtime)


def main():
    argv = argparse.ArgumentParser(description=__doc__)
    argv.add_argument("--output", type=Path, help="save the JSON results")
    args = argv.parse_args()
    with tempfile.TemporaryDirectory(prefix="wm-carriers-") as path:
        rows = run(Path(path))
    report = {"rows": rows, "count": len(rows)}
    serialized = json.dumps(report, indent=2, ensure_ascii=False) + "\n"
    if args.output:
        args.output.write_text(serialized, encoding="utf-8")
    print(serialized, end="")


if __name__ == "__main__":
    main()
