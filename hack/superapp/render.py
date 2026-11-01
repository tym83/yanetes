#!/usr/bin/env python3
"""Render captured terminal text with Chrome; preserve every output character."""
import argparse
import html
from pathlib import Path
import subprocess
import tempfile
import textwrap

p = argparse.ArgumentParser()
p.add_argument("files", nargs="+", type=Path)
p.add_argument("--chrome", default="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
a = p.parse_args()
for source in a.files:
    text = source.read_text()
    # Pre-wrap is visual only; the source transcript remains unmodified.
    width = 1360
    columns = 132
    lines = sum(max(1, len(textwrap.wrap(line, columns, replace_whitespace=False,
                                       drop_whitespace=False))) for line in text.splitlines())
    height = max(340, 110 + lines * 22)
    document = """<!doctype html><meta charset="utf-8"><style>
body{margin:0;padding:24px;background:#eef0f3;box-sizing:border-box}
main{border:1px solid #39424e;border-radius:10px;overflow:hidden;background:#141b24;color:#dce5f0}
header{font:14px -apple-system,BlinkMacSystemFont,sans-serif;background:#222e3b;padding:12px 20px;color:#b4c4d8}
pre{font:16px/22px Menlo,monospace;margin:0;padding:18px 22px;white-space:pre-wrap;overflow-wrap:anywhere}
</style><main><header>Яnetes · live cluster · captured terminal output</header><pre>""" + html.escape(text) + "</pre></main>"
    target = source.with_suffix(".png")
    with tempfile.TemporaryDirectory(prefix="yanetes-render-") as tmp:
        page = Path(tmp, "capture.html")
        page.write_text(document)
        result = subprocess.run([a.chrome, "--headless=new", "--disable-gpu", "--hide-scrollbars",
                                 "--disable-background-networking", "--no-first-run",
                                 "--user-data-dir=" + str(Path(tmp, "profile")),
                                 f"--window-size={width},{height}", "--force-device-scale-factor=1",
                                 "--virtual-time-budget=1000", "--screenshot=" + str(target.resolve()),
                                 page.as_uri()], capture_output=True, text=True, timeout=45)
        if result.returncode or not target.exists():
            raise SystemExit(result.stderr)
    print(f"{target}: {width}x{height}")
