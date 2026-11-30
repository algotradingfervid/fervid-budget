#!/usr/bin/env python3
"""Checks a finished tutorial from the MP4 and its voice stem. Exits 1 on any failure.

    python3 tests/tutorials/check-video.py output/tutorials/videos/<slug>.mp4 [--voice-stem PATH]

The voice stem (narration only, written by add-ambience.py) defaults to
output/tutorials/videos/stems/<slug>-voice.m4a. The final mix has music and room
tone under it and is never silent, so every silence is measured on the voice
stem and every level on the mix. The JSON beside the MP4 (make-tutorial.py) says
where each transition was meant to be; every number below is measured:

  duration     180-360 s (3 to 6 minutes)
  transitions  for each scene boundary, the transition card (its solid colour
               fills the top band of the frame) is fully on screen for >= 1.5 s,
               and the VOICE STEM is silent >= 1.5 s covering the whole time the
               card is up (no narration under the card); the MIX under the card is
               not silent (> -60 LUFS momentary) but quiet (<= speech - 10 LU)
  loudness     MIX integrated -16 +/- 1 LUFS, true peak <= -1.5 dBTP (ebur128)
  gaps         VOICE STEM has at least (sentences - 1) silences of >= 0.35 s
  pauses       in every sentence pause (voice silent, not a card, not before the
               first or after the last sentence) the MIX momentary loudness is
               >= 15 LU below the speech's short-term loudness (median S of the
               mix while the voice speaks), and is not dead air (> -70 LUFS)
"""

import json
import os
import re
import shutil
import statistics
import subprocess
import sys
from pathlib import Path

FFMPEG = "/opt/homebrew/bin/ffmpeg" if os.path.exists("/opt/homebrew/bin/ffmpeg") else shutil.which("ffmpeg")
FFPROBE = "/opt/homebrew/bin/ffprobe" if os.path.exists("/opt/homebrew/bin/ffprobe") else shutil.which("ffprobe")

FPS = 25
CARD_RGB = (0x15, 0x23, 0x3D)  # overlay.ts TRANSITION_BG
MIN_TRANSITION = 1.5
SILENCE_DB = -50  # on the voice stem
MIN_GAP = 0.35
DURATION = (180, 360)
LUFS = (-17.0, -15.0)
MAX_TRUE_PEAK = -1.5


def stderr_of(args):
    return subprocess.run(args, capture_output=True, text=True).stderr


def silences(mp4, min_d):
    err = stderr_of([FFMPEG, "-hide_banner", "-i", str(mp4), "-vn", "-af",
                     f"silencedetect=noise={SILENCE_DB}dB:d={min_d}", "-f", "null", "-"])
    starts = [float(x) for x in re.findall(r"silence_start: (-?[\d.]+)", err)]
    ends = [float(x) for x in re.findall(r"silence_end: ([\d.]+)", err)]
    if len(ends) < len(starts):  # silent to the very end
        ends.append(float("inf"))
    return list(zip(starts, ends))


def card_runs(mp4, start, dur):
    """Runs of consecutive frames (as (t0, t1) seconds) showing the transition card."""
    w, h = 64, 40
    args = [FFMPEG, "-hide_banner", "-loglevel", "error", "-ss", f"{max(start, 0):.3f}", "-i", str(mp4),
            "-t", f"{dur:.3f}", "-vf", f"fps={FPS},scale={w}:{h}", "-f", "rawvideo", "-pix_fmt", "rgb24", "-"]
    data = subprocess.run(args, capture_output=True).stdout
    size = w * h * 3
    t_base = max(start, 0)
    hits = []
    for i in range(len(data) // size):
        f = data[i * size:(i + 1) * size]
        # Top band, rows 1-3 (y 20-80 of 800), columns 16-56 (x 320-1120): no card text there.
        px = [f[(y * w + x) * 3:(y * w + x) * 3 + 3] for y in range(1, 4) for x in range(16, 56)]
        mean = [sum(p[c] for p in px) / len(px) for c in range(3)]
        hits.append(all(abs(mean[c] - CARD_RGB[c]) < 12 for c in range(3)))
    runs, run_start = [], None
    for i, hit in enumerate(hits + [False]):
        if hit and run_start is None:
            run_start = i
        if not hit and run_start is not None:
            runs.append((t_base + run_start / FPS, t_base + i / FPS))
            run_start = None
    return runs


PAUSE_BELOW_SPEECH = 15.0  # LU
CARD_BELOW_SPEECH = 10.0  # LU
AMBIENCE_FLOOR = -70.0  # LUFS: quieter than this counts as dead air
CARD_FLOOR = -60.0
SPEECH_M = -35.0  # voice-stem momentary loudness above this = speaking
MARGIN = 0.02


def loudness_frames(path):
    """{frame index (100 ms): (M, S)} from ebur128's per-frame log."""
    err = stderr_of([FFMPEG, "-hide_banner", "-nostats", "-i", str(path), "-vn", "-af", "ebur128", "-f", "null", "-"])
    out = {}
    for t, m, s in re.findall(r"t:\s*([\d.]+)\s+TARGET:\S+ LUFS\s+M:\s*(-?[\d.]+|-inf)\s+S:\s*(-?[\d.]+|-inf)", err):
        out[round(float(t) * 10)] = (float(m), float(s))
    return out


def analyse(mix, voice, transitions):
    """Speech short-term loudness and the mix's momentary loudness in sentence pauses and under cards."""
    vf, mf = loudness_frames(voice), loudness_frames(mix)
    speaking = [k for k, (m, _) in vf.items() if m > SPEECH_M and k in mf]
    speech_st = statistics.median(mf[k][1] for k in speaking)
    quiet = silences(voice, 0.5)
    first_voice = min(k for k in speaking) / 10 - 0.4
    last_voice = max(k for k in speaking) / 10
    cards = [(t["start"] - 0.5, t["end"] + 0.6) for t in transitions]

    def frames_inside(s0, s1):  # frames whose 400 ms window lies wholly inside [s0, s1]
        return [k for k in mf if s0 + MARGIN <= k / 10 - 0.4 and k / 10 <= s1 - MARGIN]

    pauses = []  # (s0, s1, [M...])
    for s0, s1 in quiet:
        if s1 == float("inf") or s0 < first_voice or s1 > last_voice + 0.5:
            continue  # title card before the first sentence, closing card after the last
        if any(s0 < c1 and s1 > c0 for c0, c1 in cards):
            continue
        ks = frames_inside(s0, s1)
        if ks:
            pauses.append((s0, s1, [mf[k][0] for k in ks]))
    card_levels = []
    for t in transitions:
        ks = frames_inside(t["opaqueStart"], t["opaqueEnd"])
        card_levels.append([mf[k][0] for k in ks])
    return speech_st, pauses, card_levels


def main():
    args = sys.argv[1:]
    voice = None
    if "--voice-stem" in args:
        i = args.index("--voice-stem")
        voice = Path(args[i + 1]).resolve()
        del args[i:i + 2]
    if len(args) != 1:
        sys.exit(__doc__)
    mp4 = Path(args[0]).resolve()
    meta = json.loads(mp4.with_suffix(".json").read_text())
    voice = voice or mp4.parent / "stems" / f"{mp4.stem}-voice.m4a"
    if not voice.exists():
        sys.exit(f"no voice stem: {voice}")
    failures = []

    def verdict(ok, msg):
        print(f"  {'PASS' if ok else 'FAIL'}  {msg}")
        if not ok:
            failures.append(msg)

    print(f"{mp4.name}  (voice stem {voice.name})")
    duration = float(subprocess.run([FFPROBE, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(mp4)],
                                    capture_output=True, text=True).stdout)
    verdict(DURATION[0] <= duration <= DURATION[1], f"duration {duration:.1f} s, allowed {DURATION[0]}-{DURATION[1]} s")

    speech_st, pauses, card_levels = analyse(mp4, voice, meta["transitions"])

    quiet = silences(voice, 0.2)
    print(f"transitions ({len(meta['transitions'])}), narration measured on the voice stem:")
    for t, levels in zip(meta["transitions"], card_levels):
        runs = card_runs(mp4, t["start"] - 0.8, t["end"] - t["start"] + 1.6)
        if not runs:
            verdict(False, f"{t['label']}: no transition card found near {t['start']:.2f} s")
            continue
        c0, c1 = max(runs, key=lambda r: r[1] - r[0])
        card = c1 - c0
        mid = (c0 + c1) / 2
        around = [s for s in quiet if s[0] <= mid <= s[1]]
        if around:
            s0, s1 = around[0]
            silent = s1 - s0
            covers = s0 <= c0 + 0.02 and s1 >= c1 - 0.02
        else:
            s0 = s1 = mid
            silent, covers = 0.0, False
        verdict(card >= MIN_TRANSITION and silent >= MIN_TRANSITION and covers,
                f"{t['label']:<8} at {c0:7.2f} s: card on screen {card:.2f} s; no narration {silent:.2f} s ({s0:.2f}-{s1:.2f})"
                f"{'' if covers else ' — DOES NOT COVER THE CARD'}")
        lo, hi = (min(levels), max(levels)) if levels else (float("-inf"), float("-inf"))
        verdict(lo > CARD_FLOOR and hi <= speech_st - CARD_BELOW_SPEECH,
                f"{t['label']:<8} ambience under the card {lo:.1f} to {hi:.1f} LUFS (needs > {CARD_FLOOR} and <= {speech_st - CARD_BELOW_SPEECH:.1f})")

    err = stderr_of([FFMPEG, "-hide_banner", "-nostats", "-i", str(mp4), "-vn", "-af", "ebur128=peak=true", "-f", "null", "-"])
    summary = err[err.rfind("Summary:"):]
    i_lufs = float(re.search(r"I:\s+(-?[\d.]+) LUFS", summary).group(1))
    tp = float(re.search(r"True peak:\s+Peak:\s+(-?[\d.]+|-inf) dBFS", summary).group(1))
    print("loudness (mix):")
    verdict(LUFS[0] <= i_lufs <= LUFS[1], f"integrated {i_lufs:.1f} LUFS (target -16, allowed {LUFS[0]} to {LUFS[1]})")
    verdict(tp <= MAX_TRUE_PEAK, f"true peak {tp:.1f} dBTP (allowed <= {MAX_TRUE_PEAK})")

    gaps = [s for s in quiet if s[1] - s[0] >= MIN_GAP]
    need = meta["sentences"] - 1
    lengths = sorted(round(s[1] - s[0], 2) for s in gaps if s[1] != float("inf"))
    print("sentence gaps (voice stem):")
    verdict(len(gaps) >= need, f"{len(gaps)} silences >= {MIN_GAP} s for {meta['sentences']} sentences (need >= {need}); "
                               f"shortest {lengths[0] if lengths else '-'} s, median {lengths[len(lengths) // 2] if lengths else '-'} s")

    print("ambience in sentence pauses (mix, momentary):")
    levels = [m for _, _, ms in pauses for m in ms]
    loudest = max(pauses, key=lambda p: max(p[2])) if pauses else None
    verdict(bool(pauses), f"{len(pauses)} sentence pauses measured ({len(levels)} momentary frames)")
    if pauses:
        worst = max(levels)
        verdict(worst <= speech_st - PAUSE_BELOW_SPEECH,
                f"loudest pause {worst:.1f} LUFS at {loudest[0]:.2f}-{loudest[1]:.2f} s; speech short-term {speech_st:.1f} LUFS; "
                f"{speech_st - worst:.1f} LU below (needs >= {PAUSE_BELOW_SPEECH})")
        verdict(statistics.median(levels) > AMBIENCE_FLOOR,
                f"median pause {statistics.median(levels):.1f} LUFS, quietest {min(levels):.1f} (needs > {AMBIENCE_FLOOR}: no dead air)")

    if failures:
        print(f"FAILED: {len(failures)} check(s)")
        sys.exit(1)
    print("ALL CHECKS PASSED")


if __name__ == "__main__":
    main()
