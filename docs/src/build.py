#!/usr/bin/env python3
"""Builds the MPC Cloud Sync site (docs/*.html) from the page bodies below. Run: python3 docs/src/build.py"""
import os, html
HERE = os.path.dirname(os.path.abspath(__file__)); OUT = os.path.dirname(HERE)
REPO = "https://github.com/MPCCloudSync/MPCCloudSync"
PAGES = [("index.html", "Home"), ("setup.html", "Setup"), ("manual.html", "User manual"), ("privacy.html", "Privacy")]

def page(fn, title, body, desc):
    nav = "".join(f'<a href="{f}"{" class=on" if f == fn else ""}>{t}</a>' for f, t in PAGES) + f'<a href="{REPO}">GitHub</a>'
    return f"""<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{html.escape(title)}</title><meta name="description" content="{html.escape(desc)}">
<link rel="icon" href="assets/favicon.png"><link rel="stylesheet" href="assets/site.css"></head>
<body><header><div class="bar"><a href="index.html"><img src="assets/logo.png" alt=""></a><a class="name" href="index.html">MPC Cloud Sync</a><nav>{nav}</nav></div></header>
<main>
{body}
</main>
<footer><div>MPC Cloud Sync is free, open-source software (MIT license). It isn't made by or affiliated with Akai Professional, inMusic, Microsoft or Google. <a href="privacy.html">Privacy policy</a> · <a href="{REPO}/issues">Questions and problems</a></div></footer>
<script src="assets/copy.js" defer></script>
</body></html>
"""

for fn in os.listdir(HERE):
    if not fn.endswith(".body.html"): continue
    src = open(os.path.join(HERE, fn), encoding="utf-8").read()
    head, body = src.split("\n---\n", 1)
    meta = dict(l.split(": ", 1) for l in head.strip().splitlines())
    out = fn.replace(".body", "")
    open(os.path.join(OUT, out), "w", encoding="utf-8").write(page(out, meta["title"], body.replace("{REPO}", REPO), meta["description"]))
    print("wrote", out)
