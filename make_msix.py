#!/usr/bin/env python3
"""Build an unsigned MSIX package of Shalabi Search for Microsoft Store submission.

The Store signs the package itself, so no certificate is needed here.
Identity values come from Partner Center > your app > Product identity:

  MSIX_IDENTITY_NAME            Package/Identity/Name           e.g. 12345Shalabi.ShalabiSearch
  MSIX_PUBLISHER                Package/Identity/Publisher      e.g. CN=1A2B3C4D-....
  MSIX_PUBLISHER_DISPLAY_NAME   Package/Properties/PublisherDisplayName

Files are compressed the way makeappx does it: each 64 KiB block is deflated
on its own (full flush at every block boundary), and the block map records the
SHA-256 of each uncompressed block together with its compressed size.
"""
import argparse
import base64
import hashlib
import os
import sys
import struct
import zipfile
import zlib
from xml.sax.saxutils import escape, quoteattr

ROOT = os.path.dirname(os.path.abspath(__file__))
BLOCK = 64 * 1024


def make_assets():
    """Store logos generated from app.ico (needs Pillow: pip install pillow)."""
    import io
    from PIL import Image
    ico = Image.open(os.path.join(ROOT, "app.ico"))
    ico.size = max(ico.info.get("sizes", [ico.size]))
    src = ico.convert("RGBA")

    def square(n, pad=0.0):
        im = Image.new("RGBA", (n, n), (0, 0, 0, 0))
        s = int(n * (1 - 2 * pad))
        im.paste(src.resize((s, s), Image.LANCZOS), ((n - s) // 2, (n - s) // 2))
        return im

    out = {"Square150x150Logo.png": square(150, 0.12), "Square44x44Logo.png": square(44), "StoreLogo.png": square(50)}
    for n in (16, 24, 48, 256):
        out["Square44x44Logo.targetsize-%d_altform-unplated.png" % n] = square(n)
    wide = Image.new("RGBA", (310, 150), (0, 0, 0, 0))
    wide.paste(src.resize((110, 110), Image.LANCZOS), (100, 20))
    out["Wide310x150Logo.png"] = wide
    res = {}
    for k, im in out.items():
        b = io.BytesIO()
        im.save(b, "PNG")
        res[k] = b.getvalue()
    return res


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--version", required=True, help="four-part version, e.g. 1.3.1.0")
    ap.add_argument("--out", required=True)
    ap.add_argument("--name", default=os.environ.get("MSIX_IDENTITY_NAME", ""))
    ap.add_argument("--publisher", default=os.environ.get("MSIX_PUBLISHER", ""))
    ap.add_argument("--publisher-display-name", default=os.environ.get("MSIX_PUBLISHER_DISPLAY_NAME", ""))
    ap.add_argument("--loose-dir", help="also write the unpacked files here (for Add-AppxPackage -Register testing)")
    a = ap.parse_args()
    missing = [k for k, v in (("MSIX_IDENTITY_NAME", a.name), ("MSIX_PUBLISHER", a.publisher),
                              ("MSIX_PUBLISHER_DISPLAY_NAME", a.publisher_display_name)) if not v]
    if missing:
        sys.exit("missing Partner Center values: " + ", ".join(missing))
    parts = a.version.split(".")
    if len(parts) != 4 or not all(p.isdigit() for p in parts):
        sys.exit("version must have four numbers, e.g. 1.3.1.0")
    if parts[3] != "0":
        sys.exit("Microsoft Store requires the last version number to be 0")

    tmpl = open(os.path.join(ROOT, "msix-manifest.xml.in"), encoding="utf-8").read()
    manifest = (tmpl.replace("@NAME@", escape(a.name))
                    .replace("@PUBLISHER@", escape(a.publisher))
                    .replace("@PUBLISHER_DISPLAY_NAME@", escape(a.publisher_display_name))
                    .replace("@VER@", a.version)).encode("utf-8")

    files = [("ShalabiSearch.exe", open(a.exe, "rb").read())]
    for f, data in sorted(make_assets().items()):
        files.append(("Assets/" + f, data))
    files.append(("AppxManifest.xml", manifest))

    def deflate_blocks(data):
        c = zlib.compressobj(9, zlib.DEFLATED, -15)
        out, sizes = [], []
        n = max(1, (len(data) + BLOCK - 1) // BLOCK)
        for i in range(n):
            chunk = data[i * BLOCK:(i + 1) * BLOCK]
            part = c.compress(chunk) + c.flush(zlib.Z_FINISH if i == n - 1 else zlib.Z_FULL_FLUSH)
            out.append(part)
            sizes.append(len(part))
        return b"".join(out), sizes

    entries = []  # (name, raw, stored_bytes, method)
    bm = ['<?xml version="1.0" encoding="UTF-8" standalone="no"?>',
          '<BlockMap xmlns="http://schemas.microsoft.com/appx/2010/blockmap" '
          'HashMethod="http://www.w3.org/2001/04/xmlenc#sha256">']
    for name, data in files:
        comp, sizes = deflate_blocks(data)
        lfh = 30 + len(name.encode("utf-8"))  # local file header, no extra field
        bm.append('<File Name=%s Size="%d" LfhSize="%d">' % (quoteattr(name.replace("/", "\\")), len(data), lfh))
        for i, sz in enumerate(sizes):
            chunk = data[i * BLOCK:(i + 1) * BLOCK]
            if not chunk:
                break
            bm.append('<Block Hash="%s" Size="%d"/>' % (base64.b64encode(hashlib.sha256(chunk).digest()).decode(), sz))
        bm.append("</File>")
        entries.append((name, data, comp, 8))
    bm.append("</BlockMap>")
    blockmap = "".join(bm).encode("utf-8")

    content_types = ('<?xml version="1.0" encoding="UTF-8"?>'
                     '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
                     '<Default Extension="exe" ContentType="application/x-msdownload"/>'
                     '<Default Extension="png" ContentType="image/png"/>'
                     '<Override PartName="/AppxManifest.xml" ContentType="application/vnd.ms-appx.manifest+xml"/>'
                     '<Override PartName="/AppxBlockMap.xml" ContentType="application/vnd.ms-appx.blockmap+xml"/>'
                     '</Types>').encode("utf-8")
    for name, data in (("AppxBlockMap.xml", blockmap), ("[Content_Types].xml", content_types)):
        entries.append((name, data, deflate_blocks(data)[0], 8))

    # minimal zip writer: local headers without extra fields, sizes known up front
    os.makedirs(os.path.dirname(os.path.abspath(a.out)), exist_ok=True)
    dostime, dosdate = 0, ((2026 - 1980) << 9) | (1 << 5) | 1
    central, off = [], 0
    with open(a.out, "wb") as f:
        for name, raw, comp, method in entries:
            nb = name.encode("utf-8")
            crc = zlib.crc32(raw) & 0xFFFFFFFF
            f.write(struct.pack("<IHHHHHIIIHH", 0x04034B50, 20, 0, method, dostime, dosdate,
                                crc, len(comp), len(raw), len(nb), 0) + nb + comp)
            central.append(struct.pack("<IHHHHHHIIIHHHHHII", 0x02014B50, 20, 20, 0, method, dostime, dosdate,
                                       crc, len(comp), len(raw), len(nb), 0, 0, 0, 0, 0, off) + nb)
            off += 30 + len(nb) + len(comp)
        cd = b"".join(central)
        f.write(cd)
        f.write(struct.pack("<IHHHHIIH", 0x06054B50, 0, 0, len(entries), len(entries), len(cd), off, 0))
    with zipfile.ZipFile(a.out) as z:
        bad = z.testzip()
        if bad:
            sys.exit("zip check failed at " + bad)
    if a.loose_dir:
        for name, data in files:
            p = os.path.join(a.loose_dir, name)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "wb").write(data)
    print("built", a.out, a.version)


if __name__ == "__main__":
    main()
