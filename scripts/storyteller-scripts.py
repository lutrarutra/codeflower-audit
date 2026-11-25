"""Adds the sha256 of the scripts a storyteller checkout inlines in reports to codeflower-audit's allowlist.

usage: python3 scripts/storyteller-scripts.py STORYTELLER_DIR storyteller_scripts.json
"""
import hashlib
import json
import re
import sys
from pathlib import Path

storyteller, out = Path(sys.argv[1]), Path(sys.argv[2])
assets = storyteller / "src" / "storyteller" / "assets"
version = re.search(r'^version = "([^"]+)"', (storyteller / "pyproject.toml").read_text(), re.M).group(1)
render = (storyteller / "src" / "storyteller" / "render.py").read_text()
# runtime.js, comments.js and the libraries in render.LIBRARIES: what render.py puts in <script> elements.
names = sorted(set(re.findall(r"asset_text\('([^']+\.js)'\)", render)) | set(re.findall(r'"(vendor/[^"]+\.js)"', render)))
known = json.loads(out.read_text()) if out.exists() else {}
for name in names:
    text = (assets / name).read_text(encoding="utf-8").replace("\r\n", "\n")
    digest = hashlib.sha256(text.encode("utf-8")).hexdigest()
    known.setdefault(digest, f"storyteller {version} {name}")
out.write_text(json.dumps(dict(sorted(known.items())), indent=2) + "\n")
print(f"{out}: {len(names)} scripts of storyteller {version}, {len(known)} known")
