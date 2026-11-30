#!/usr/bin/env python3
"""Build the tutorial hub page: output/tutorials/index.html.

Reads every output/tutorials/videos/*.json (written by make-tutorial.py) and the
setup series list (videos 1-19) in tests/tutorials/story.ts, and writes one self-contained HTML page
with inline CSS and JS. All links are relative, so the page works opened from
disk (file://) and when output/tutorials/ is zipped and shared.

Videos not recorded yet show as "Coming soon". Run it again whenever a video
is added:

    python3 tests/tutorials/make-hub.py
"""

import html
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
STORY = ROOT / "tests" / "tutorials" / "story.ts"
OUT_DIR = ROOT / "output" / "tutorials"
VIDEOS = OUT_DIR / "videos"

SERIES_TITLE = "Setting up DOSA for a new company"

# Used only if story.ts cannot be read; keep in step with `videos` there.
FALLBACK_SERIES = [
    (1, "01-welcome-and-first-sign-in", "Welcome, first sign-in and the setup roadmap"),
    (2, "02-company-rules", "Company rules"),
    (3, "03-roles-and-people", "Roles and people"),
    (4, "04-projects-and-expense-heads", "Projects and expense heads"),
    (5, "05-budgets-and-monthly-plans", "Budgets and monthly plans"),
    (6, "06-vendors-and-bank-details", "Vendors and their bank details"),
    (7, "07-recoverables-and-notifications", "Recoverable categories and notifications"),
    (8, "08-go-live-check", "Go-live check: the first request, end to end"),
]

# One line per video until its JSON (with the real summary) exists.
# Taken from the roadmap in scripts/01-welcome.md.
PLANNED_SUMMARY = {
    1: "Sign in for the first time, make the password your own, and see the setup plan.",
    2: "Set the company rules before the first request, so every request number has the same shape.",
    3: "Add your people, each with someone to approve their requests.",
    4: "Create projects and expense heads: where spending is booked.",
    5: "Give each expense head a budget for each month.",
    6: "Add vendors and their bank details, so accounts knows whom to pay.",
    7: "Set up recoverable categories for money that comes back, and who gets an email, and when.",
    8: "One real request, approved, paid, and counted against the budget.",
}

# The setup checklist at the bottom of the page: what is done in each video.
CHECKLIST = {
    1: ["Sign in with the web address and first password you were given",
        "Change the first password to one of your own"],
    2: ["Set how request numbers look",
        "Decide whether every request needs a supporting document",
        "Choose the payment modes your company uses"],
    3: ["Add each person with the right role",
        "Give every requester someone to approve their requests"],
    4: ["Create your projects",
        "Add the expense heads under each project"],
    5: ["Enter a monthly budget for each expense head"],
    6: ["Add your vendors",
        "Enter each vendor's bank details"],
    7: ["Add any recoverable categories your company needs",
        "Fill in the email settings and decide who is told, and when"],
    8: ["Raise a first request",
        "Approve it",
        "Pay it, and see it counted against the budget"],
}


def read_series():
    try:
        text = STORY.read_text(encoding="utf-8")
    except OSError:
        return FALLBACK_SERIES
    found = re.findall(
        r"\{\s*n:\s*(\d+),\s*slug:\s*'([^']+)',\s*title:\s*'((?:[^'\\]|\\.)*)'", text)
    series = [(int(n), slug, title.replace("\\'", "'")) for n, slug, title in found]
    series = [v for v in series if v[0] <= 19]  # the hub lists the setup series only
    if len(series) != 8:
        print(f"make-hub: found {len(series)} videos in story.ts, using the built-in list",
              file=sys.stderr)
        return FALLBACK_SERIES
    return series


def read_videos():
    """slug -> (metadata, captions text) for every video whose four files exist."""
    ready = {}
    for path in sorted(VIDEOS.glob("*.json")):
        try:
            meta = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError) as err:
            print(f"make-hub: skipping {path.name}: {err}", file=sys.stderr)
            continue
        slug = meta.get("slug") or path.stem
        files = meta.get("files") or {}
        names = {
            "video": files.get("video", f"{slug}.mp4"),
            "captions": files.get("captions", f"{slug}.vtt"),
            "poster": files.get("poster", f"{slug}.jpg"),
        }
        missing = [n for n in names.values() if not (VIDEOS / n).is_file()]
        if missing:
            print(f"make-hub: {slug} is missing {', '.join(missing)}; shown as coming soon",
                  file=sys.stderr)
            continue
        meta["files"] = names
        vtt = (VIDEOS / names["captions"]).read_text(encoding="utf-8")
        ready[slug] = (meta, vtt)
    return ready


def fmt_duration(seconds):
    total = int(round(seconds))
    m, s = divmod(total, 60)
    return f"{m} min {s:02d} s" if m else f"{s} s"


def build_items(series, ready):
    items = []
    for n, slug, title in series:
        num = f"{n:02d}"
        meta, vtt = ready.get(slug, (None, None))
        item = {
            "n": n,
            "id": num,
            "slug": slug,
            "title": title,
            "ready": meta is not None,
            "summary": PLANNED_SUMMARY.get(n, ""),
            "checklist": CHECKLIST.get(n, []),
        }
        if meta:
            item.update({
                "title": meta.get("title") or title,
                "summary": meta.get("summary") or item["summary"],
                "bullets": meta.get("bullets") or [],
                "recap": meta.get("recap") or [],
                "duration": meta.get("duration") or 0,
                "durationText": fmt_duration(meta.get("duration") or 0),
                "chapters": [
                    {"title": c["title"], "start": float(c["start"]),
                     "time": fmt_clock(float(c["start"]))}
                    for c in meta.get("chapters") or []
                ],
                "video": "videos/" + meta["files"]["video"],
                "captions": "videos/" + meta["files"]["captions"],
                "poster": "videos/" + meta["files"]["poster"],
                "vtt": vtt,
            })
        items.append(item)
    return items


def fmt_clock(seconds):
    m, s = divmod(int(seconds), 60)
    return f"{m}:{s:02d}"


def esc(s):
    return html.escape(str(s), quote=True)


def card_html(it):
    label = f"Video {it['n']}"
    if it["ready"]:
        return f"""
      <li class="card">
        <a class="card-link" href="#{it['id']}" data-id="{it['id']}">
          <span class="poster"><img src="{esc(it['poster'])}" alt="Title card for video {it['n']}: {esc(it['title'])}" loading="lazy" width="1280" height="800"></span>
          <span class="card-body">
            <span class="card-meta"><span class="num">{label}</span><span class="dur">{esc(it['durationText'])}</span></span>
            <span class="card-title">{esc(it['title'])}</span>
            <span class="card-sum">{esc(one_line(it['summary']))}</span>
          </span>
        </a>
      </li>"""
    return f"""
      <li class="card soon" id="card-{it['id']}">
        <div class="card-link" aria-disabled="true">
          <span class="poster poster-soon" aria-hidden="true"><span>{it['n']}</span></span>
          <span class="card-body">
            <span class="card-meta"><span class="num">{label}</span><span class="badge">Coming soon</span></span>
            <span class="card-title">{esc(it['title'])}</span>
            <span class="card-sum">{esc(one_line(it['summary']))}</span>
          </span>
        </div>
      </li>"""


def one_line(text):
    """The first sentence, so each card shows one line of summary."""
    first = re.split(r"(?<=[.!?])\s", text.strip(), maxsplit=1)[0]
    return first


def checklist_html(items):
    groups = []
    for it in items:
        boxes = "".join(
            f'<li><label><input type="checkbox" data-key="{it["id"]}-{i}"> '
            f'<span>{esc(step)}</span></label></li>'
            for i, step in enumerate(it["checklist"], 1))
        link = (f'<a href="#{it["id"]}">{esc(it["title"])}</a>' if it["ready"]
                else f'{esc(it["title"])} <span class="badge">Coming soon</span>')
        groups.append(f"""
        <li class="check-group">
          <h3><span class="num">Video {it['n']}</span> {link}</h3>
          <ul class="checks">{boxes}</ul>
        </li>""")
    return "".join(groups)


PAGE = """<!doctype html>
<html lang="en-IN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>DOSA setup videos</title>
<meta name="description" content="__SERIES__: eight short videos for the people setting up DOSA.">
<style>
:root {
  color-scheme: light;
  --paper: #f4efe8;
  --surface: #fbfaf7;
  --surface-2: #f1eee8;
  --line: #ddd6cc;
  --line-2: #cfc6b9;
  --ink: #221d19;
  --ink-2: #403c37;
  --muted: #5f5952;
  --brand: #a83a1d;
  --brand-2: #7f2b16;
  --brand-tint: #fff1ea;
  --brand-tint-2: #f8dccf;
  --ok: #0f633d;
  --focus: #245b8f;
  --font-ui: Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  --font-display: Georgia, "Times New Roman", serif;
  --r: 12px;
  --shadow-1: 0 1px 2px rgba(31, 39, 37, .07);
  --shadow-2: 0 2px 4px rgba(31, 39, 37, .06), 0 12px 28px rgba(31, 39, 37, .10);
}
*, *::before, *::after { box-sizing: border-box; }
html { -webkit-text-size-adjust: 100%; }
body { margin: 0; background: var(--paper); color: var(--ink); font: 400 17px/1.55 var(--font-ui); }
a { color: var(--brand); text-underline-offset: 3px; }
a:hover { color: var(--brand-2); }
:focus-visible { outline: 3px solid var(--focus); outline-offset: 2px; border-radius: 4px; }
h1, h2, h3 { font-family: var(--font-display); font-weight: 700; line-height: 1.15; margin: 0; }
.wrap { max-width: 1120px; margin: 0 auto; padding: 0 28px; }
.skip { position: absolute; left: -999px; top: 8px; background: var(--surface); padding: 8px 12px; z-index: 10; }
.skip:focus { left: 8px; }

header.hero { padding: 56px 0 28px; }
.kicker { font-weight: 700; font-size: 13px; letter-spacing: .14em; text-transform: uppercase; color: var(--brand); margin: 0 0 14px; }
.hero h1 { font-size: clamp(32px, 5vw, 50px); max-width: 18ch; }
.rule { width: 72px; height: 3px; background: var(--brand); margin: 22px 0; border: 0; }
.intro { max-width: 62ch; font-size: 19px; color: var(--ink-2); margin: 0 0 12px; }

.before { background: var(--surface); border: 1px solid var(--line); border-left: 5px solid var(--brand); border-radius: var(--r);
  padding: 20px 24px; margin: 18px 0 8px; box-shadow: var(--shadow-1); max-width: 760px; }
.before h2 { font-size: 22px; margin-bottom: 10px; }
.before ul { margin: 0; padding-left: 20px; }
.before li { margin: 6px 0; }

section { padding: 30px 0; }
section > h2 { font-size: 28px; margin-bottom: 6px; }
.sub { color: var(--muted); margin: 0 0 20px; }

/* Series cards */
.cards { list-style: none; margin: 0; padding: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 20px; }
.card-link { display: flex; flex-direction: column; height: 100%; background: var(--surface); border: 1px solid var(--line); border-radius: var(--r);
  overflow: hidden; text-decoration: none; color: inherit; box-shadow: var(--shadow-1); transition: box-shadow .15s, transform .15s, border-color .15s; }
a.card-link:hover { box-shadow: var(--shadow-2); transform: translateY(-2px); border-color: var(--line-2); color: inherit; }
a.card-link:focus-visible { outline-offset: 3px; border-radius: var(--r); }
a.card-link[aria-current="true"] { border-color: var(--brand); box-shadow: 0 0 0 2px var(--brand), var(--shadow-2); }
.poster { display: block; aspect-ratio: 16 / 10; background: var(--surface-2); border-bottom: 1px solid var(--line); }
.poster img { display: block; width: 100%; height: 100%; object-fit: cover; }
.poster-soon { display: grid; place-items: center; background: repeating-linear-gradient(135deg, var(--surface-2) 0 14px, #ece6dd 14px 28px); }
.poster-soon span { font: 700 64px/1 var(--font-display); color: var(--line-2); }
.card-body { display: flex; flex-direction: column; gap: 6px; padding: 16px 18px 20px; }
.card-meta { display: flex; justify-content: space-between; align-items: center; gap: 8px; font-size: 14px; color: var(--muted); }
.num { font-family: var(--font-ui); font-weight: 700; font-size: 12px; letter-spacing: .12em; text-transform: uppercase; color: var(--brand); }
.card-title { font: 700 21px/1.2 var(--font-display); }
.card-sum { color: var(--ink-2); font-size: 15px; display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; }
.soon .card-link { box-shadow: none; background: transparent; border-style: dashed; }
.soon .card-title { color: var(--ink-2); }
.badge { display: inline-block; font: 600 12px/1 var(--font-ui); letter-spacing: .02em; padding: 5px 9px; border-radius: 999px;
  background: var(--brand-tint); color: var(--brand-2); border: 1px solid var(--brand-tint-2); white-space: nowrap; }

/* Player */
#player[hidden] { display: none; }
#player { padding-top: 10px; }
.player-box { background: var(--surface); border: 1px solid var(--line); border-radius: var(--r); box-shadow: var(--shadow-2); padding: 24px; }
.player-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 18px; }
.player-head h2 { font-size: clamp(24px, 3.2vw, 32px); outline: none; }
.close { flex: none; }
.player-grid { display: grid; grid-template-columns: minmax(0, 1fr) 300px; gap: 24px; align-items: start; }
video { display: block; width: 100%; aspect-ratio: 16 / 10; background: #191817; border-radius: 8px; }
.chapters h3, .learn h3 { font: 700 13px/1 var(--font-ui); letter-spacing: .12em; text-transform: uppercase; color: var(--muted); margin: 0 0 10px; }
.chapters ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 4px; }
.chapters button { width: 100%; display: flex; gap: 12px; align-items: baseline; text-align: left; font: inherit; font-size: 15px; color: var(--ink);
  background: transparent; border: 1px solid transparent; border-radius: 8px; padding: 8px 10px; cursor: pointer; }
.chapters button:hover { background: var(--surface-2); }
.chapters button .t { flex: none; min-width: 3.2em; font-variant-numeric: tabular-nums; color: var(--muted); font-size: 14px; }
.chapters button[aria-current="true"] { background: var(--brand-tint); border-color: var(--brand-tint-2); color: var(--brand-2); font-weight: 600; }
.chapters button[aria-current="true"] .t { color: var(--brand); }
.learn { display: grid; grid-template-columns: 1fr 1fr; gap: 24px; margin-top: 24px; padding-top: 20px; border-top: 1px solid var(--line); }
.ticks { list-style: none; margin: 0; padding: 0; }
.ticks li { position: relative; padding-left: 28px; margin: 0 0 8px; }
.ticks li::before { content: "\\2713"; position: absolute; left: 2px; top: 0; color: var(--brand); font-weight: 700; }
.summary { color: var(--ink-2); margin: -6px 0 18px; max-width: 70ch; }
.soon-note { background: var(--brand-tint); border: 1px solid var(--brand-tint-2); border-radius: 8px; padding: 16px 18px; }
.nav { display: flex; justify-content: space-between; gap: 12px; margin-top: 24px; padding-top: 18px; border-top: 1px solid var(--line); }
.btn { display: inline-flex; align-items: center; gap: 6px; font: 600 15px/1.2 var(--font-ui); padding: 10px 16px; border-radius: 8px; cursor: pointer;
  border: 1px solid var(--line-2); background: var(--surface); color: var(--ink); text-decoration: none; }
.btn:hover { border-color: var(--brand); color: var(--brand-2); }
.btn.primary { background: var(--brand); border-color: var(--brand); color: #fff; }
.btn.primary:hover { background: var(--brand-2); color: #fff; }
.nav .btn { flex-direction: column; align-items: flex-start; gap: 2px; max-width: 48%; }
.nav .btn.primary { align-items: flex-end; text-align: right; margin-left: auto; }
.nav .btn small { font-weight: 500; font-size: 13px; opacity: .85; }

/* Checklist */
.checklist { list-style: none; margin: 0; padding: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 16px; }
.check-group { background: var(--surface); border: 1px solid var(--line); border-radius: var(--r); padding: 16px 18px; }
.check-group h3 { font-size: 18px; margin-bottom: 10px; display: flex; flex-wrap: wrap; gap: 4px 10px; align-items: baseline; }
.check-group h3 a { color: var(--ink); }
.checks { list-style: none; margin: 0; padding: 0; }
.checks li { margin: 4px 0; }
.checks label { display: flex; gap: 10px; align-items: flex-start; cursor: pointer; padding: 4px 0; }
.checks input { flex: none; width: 20px; height: 20px; margin: 2px 0 0; accent-color: var(--brand); }
.checks input:checked + span { color: var(--muted); text-decoration: line-through; text-decoration-color: var(--line-2); }
.progress { font-weight: 600; color: var(--ok); margin: 0 0 18px; }
.reset { font: inherit; font-size: 14px; background: none; border: 0; color: var(--brand); text-decoration: underline; cursor: pointer; padding: 0; margin-left: 10px; }

footer { padding: 24px 0 48px; color: var(--muted); font-size: 14px; border-top: 1px solid var(--line); margin-top: 20px; }

@media (max-width: 860px) {
  .player-grid { grid-template-columns: 1fr; }
  .learn { grid-template-columns: 1fr; }
}
@media (max-width: 560px) {
  .wrap { padding: 0 16px; }
  body { font-size: 16px; }
  header.hero { padding-top: 32px; }
  .intro { font-size: 17px; }
  .cards, .checklist { grid-template-columns: 1fr; }
  .player-box { padding: 16px; }
  .before { padding: 16px 18px; }
  .player-head { flex-direction: column-reverse; gap: 10px; }
  .close { padding: 6px 12px; font-size: 14px; }
  .nav { flex-direction: column; }
  .nav .btn, .nav .btn.primary { max-width: none; width: 100%; }
  .nav .btn.primary { order: -1; }
}
@media (prefers-reduced-motion: reduce) { * { transition: none !important; scroll-behavior: auto !important; } }
</style>
</head>
<body>
<a class="skip" href="#series">Skip to the videos</a>
<div class="wrap">
  <header class="hero">
    <p class="kicker">DOSA &middot; Video guide</p>
    <h1>__SERIES__</h1>
    <hr class="rule">
    <p class="intro">These short videos are for the person getting DOSA ready for their company: usually a project manager, a business analyst or someone in finance. You don't need any technical knowledge. We follow one example company, Sunrise Infra Projects Pvt Ltd, from an empty system to its first paid request.</p>
    <p class="intro"><strong>Please watch the videos in order.</strong> Each step builds on the one before it.</p>
    <aside class="before" aria-labelledby="before-h">
      <h2 id="before-h">Before you start</h2>
      <ul>
        <li>You need two things from whoever installed DOSA for you: <strong>the web address</strong> and <strong>the first administrator password</strong>.</li>
        <li>Set aside <strong>about an hour</strong>. The setup is eight short videos, three to six minutes each, and you can pause and do each step as you go.</li>
        <li>Tick off each step in the <a href="#checklist">setup checklist</a> at the bottom of this page as you finish it.</li>
      </ul>
    </aside>
  </header>

  <section id="player" hidden aria-labelledby="player-title">
    <div class="player-box" id="player-box"></div>
  </section>

  <section id="series" aria-labelledby="series-h">
    <h2 id="series-h">The videos</h2>
    <p class="sub">__READY__ of 8 ready. Choose a video to watch it here.</p>
    <ol class="cards">__CARDS__
    </ol>
  </section>

  <section id="checklist" aria-labelledby="checklist-h">
    <h2 id="checklist-h">Your setup checklist</h2>
    <p class="sub">Tick each step once it's done in your own DOSA. Your ticks are kept in this browser, on this computer.</p>
    <p class="progress" id="progress" aria-live="polite"></p>
    <ul class="checklist">__CHECKLIST__
    </ul>
  </section>

  <footer>DOSA &middot; __SERIES__. The example company and people in these videos are made up.</footer>
</div>

<script id="data" type="application/json">__DATA__</script>
<script>
(function () {
  "use strict";
  var items = JSON.parse(document.getElementById("data").textContent);
  var byId = {};
  items.forEach(function (it) { byId[it.id] = it; });
  var player = document.getElementById("player");
  var box = document.getElementById("player-box");
  var STORE = "fervid-tutorials-checklist-v1";

  function el(tag, attrs, text) {
    var e = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) { e.setAttribute(k, attrs[k]); });
    if (text != null) e.textContent = text;
    return e;
  }
  function list(title, rows) {
    var d = el("div");
    d.appendChild(el("h3", null, title));
    var ul = el("ul", { "class": "ticks" });
    rows.forEach(function (r) { ul.appendChild(el("li", null, r)); });
    d.appendChild(ul);
    return d;
  }
  // Browsers refuse to load a captions file straight from disk (file://), so the
  // captions are also embedded in this page and handed to the player directly.
  function captionsSrc(it) {
    if (location.protocol === "file:" && it.vtt && window.Blob && window.URL) {
      return URL.createObjectURL(new Blob([it.vtt], { type: "text/vtt" }));
    }
    return it.captions;
  }

  var current = null;
  function show(id, focus) {
    var it = byId[id];
    if (!it) { player.hidden = true; box.textContent = ""; current = null; markCards(null); return; }
    current = it;
    box.textContent = "";

    var head = el("div", { "class": "player-head" });
    var hgroup = el("div");
    hgroup.appendChild(el("p", { "class": "kicker" }, "Video " + it.n + " of " + items.length + (it.ready ? " \\u00b7 " + it.durationText : "")));
    hgroup.appendChild(el("h2", { id: "player-title", tabindex: "-1" }, it.title));
    head.appendChild(hgroup);
    var close = el("a", { "class": "btn close", href: "#series" }, "\u2190 All videos");
    head.appendChild(close);
    box.appendChild(head);
    box.appendChild(el("p", { "class": "summary" }, it.summary));

    if (it.ready) {
      var grid = el("div", { "class": "player-grid" });
      var video = el("video", { controls: "", preload: "metadata", poster: it.poster, playsinline: "" });
      video.appendChild(el("source", { src: it.video, type: "video/mp4" }));
      var track = el("track", { kind: "captions", label: "English", srclang: "en", src: captionsSrc(it) });
      video.appendChild(track);
      video.appendChild(document.createTextNode("Your browser can't play this video. "));
      var dl = el("a", { href: it.video }, "Open the video file");
      video.appendChild(dl);
      grid.appendChild(video);

      var chap = el("nav", { "class": "chapters", "aria-label": "Chapters" });
      chap.appendChild(el("h3", null, "Chapters"));
      var ol = el("ol");
      var buttons = it.chapters.map(function (c) {
        var b = el("button", { type: "button", "data-start": String(c.start) });
        b.appendChild(el("span", { "class": "t" }, c.time));
        b.appendChild(el("span", null, c.title));
        b.setAttribute("aria-label", c.title + ", starts at " + c.time);
        b.addEventListener("click", function () {
          video.currentTime = c.start;
          var p = video.play();
          if (p && p.catch) p.catch(function () {});
          highlight();
        });
        var li = el("li"); li.appendChild(b); ol.appendChild(li);
        return b;
      });
      chap.appendChild(ol);
      grid.appendChild(chap);
      box.appendChild(grid);

      function highlight() {
        var t = video.currentTime, idx = 0;
        it.chapters.forEach(function (c, i) { if (c.start <= t + 0.05) idx = i; });
        buttons.forEach(function (b, i) {
          if (i === idx) b.setAttribute("aria-current", "true"); else b.removeAttribute("aria-current");
        });
      }
      video.addEventListener("timeupdate", highlight);
      video.addEventListener("seeked", highlight);
      highlight();

      var learn = el("div", { "class": "learn" });
      if (it.bullets.length) learn.appendChild(list("In this video you will\\u2026", it.bullets));
      if (it.recap.length) learn.appendChild(list("Recap: what you'll have done", it.recap));
      box.appendChild(learn);
    } else {
      var note = el("div", { "class": "soon-note", role: "status" });
      note.appendChild(el("strong", null, "Coming soon. "));
      note.appendChild(document.createTextNode("This video is still being made. In the meantime, watch the ones before it, in order."));
      box.appendChild(note);
    }

    var nav = el("div", { "class": "nav" });
    var prev = byId[pad(it.n - 1)], next = byId[pad(it.n + 1)];
    if (prev) nav.appendChild(navBtn(prev, "\\u2190 Previous"));
    if (next) nav.appendChild(navBtn(next, "Next \\u2192", true));
    box.appendChild(nav);

    player.hidden = false;
    markCards(id);
    if (focus) {
      player.scrollIntoView({ block: "start" });
      document.getElementById("player-title").focus({ preventScroll: true });
    }
  }
  function navBtn(target, label, primary) {
    var a = el("a", { "class": "btn" + (primary ? " primary" : ""), href: "#" + target.id });
    a.appendChild(el("small", null, label));
    a.appendChild(el("span", null, target.n + ". " + target.title + (target.ready ? "" : " (coming soon)")));
    return a;
  }
  function pad(n) { return n < 10 ? "0" + n : String(n); }
  function markCards(id) {
    var links = document.querySelectorAll("a.card-link");
    for (var i = 0; i < links.length; i++) {
      if (links[i].getAttribute("data-id") === id) links[i].setAttribute("aria-current", "true");
      else links[i].removeAttribute("aria-current");
    }
  }
  function route(focus) {
    var id = location.hash.replace(/^#/, "");
    if (byId[id]) show(id, focus);
    else if (!id || id === "series") show(null);
  }
  window.addEventListener("hashchange", function () { route(true); });
  route(true);

  // Checklist, remembered in this browser.
  var state = {};
  try { state = JSON.parse(localStorage.getItem(STORE) || "{}") || {}; } catch (e) { state = {}; }
  var boxes = document.querySelectorAll(".checks input[type=checkbox]");
  var progress = document.getElementById("progress");
  function updateProgress() {
    var done = 0;
    for (var i = 0; i < boxes.length; i++) if (boxes[i].checked) done++;
    progress.textContent = done + " of " + boxes.length + " steps done" + (done === boxes.length ? ". Your company is set up!" : ".");
    if (done) {
      var r = el("button", { type: "button", "class": "reset" }, "Clear all ticks");
      r.addEventListener("click", function () {
        for (var j = 0; j < boxes.length; j++) boxes[j].checked = false;
        state = {}; save(); updateProgress();
      });
      progress.appendChild(r);
    }
  }
  function save() { try { localStorage.setItem(STORE, JSON.stringify(state)); } catch (e) {} }
  for (var i = 0; i < boxes.length; i++) {
    var b = boxes[i];
    b.checked = !!state[b.getAttribute("data-key")];
    b.addEventListener("change", function (ev) {
      var k = ev.target.getAttribute("data-key");
      if (ev.target.checked) state[k] = true; else delete state[k];
      save(); updateProgress();
    });
  }
  updateProgress();
})();
</script>
</body>
</html>
"""


def main():
    series = read_series()
    ready = read_videos()
    items = build_items(series, ready)
    data = json.dumps(items, ensure_ascii=False).replace("<", "\\u003c")
    page = (PAGE
            .replace("__CARDS__", "".join(card_html(it) for it in items))
            .replace("__CHECKLIST__", checklist_html(items))
            .replace("__READY__", str(sum(1 for it in items if it["ready"])))
            .replace("__SERIES__", esc(SERIES_TITLE))
            .replace("__DATA__", data))
    out = OUT_DIR / "index.html"
    out.write_text(page, encoding="utf-8")
    names = ", ".join(it["id"] for it in items if it["ready"]) or "none"
    print(f"wrote {out.relative_to(ROOT)}: {len(items)} videos, ready: {names}")


if __name__ == "__main__":
    main()
