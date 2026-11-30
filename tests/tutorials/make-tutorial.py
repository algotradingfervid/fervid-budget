#!/usr/bin/env python3
"""Post-production for one recorded tutorial.

    python3 tests/tutorials/make-tutorial.py <slug>

Reads output/tutorials/runs/<slug>/{video.webm,timeline.json} (written by
tutorial.ts) and writes output/tutorials/videos/<slug>.{mp4,vtt,jpg,json}.

1. Sync: the recording opens with a solid magenta flash. Its first and last
   frames in the video, against the flash times in timeline.json, give the
   offset between the engine's clock and the video's, to one frame.
2. Narration: every sentence's trimmed clip is placed at its logged time on a
   track of true digital silence, so the pauses are exactly the ones the engine
   made.
3. Mix (same for every video): high-pass 80 Hz, gentle compression, then a
   two-pass loudnorm to -16 LUFS integrated, true peak -2 dBTP (the AAC encode
   may add a few tenths; check-video.py requires <= -1.5).
4. Encode H.264/AAC MP4 (yuv420p, faststart), WebVTT captions from the same
   sentence log, a poster JPG of the title card, and a JSON file for the hub.
5. Ambience (add-ambience.py): a soft music bed and a quiet room tone go under
   the narration. The narration-only MP4 is kept as
   output/tutorials/videos/stems/<slug>-nomusic.mp4, its audio as
   stems/<slug>-voice.m4a (what check-video.py measures silences on).

Needs ffmpeg/ffprobe (Homebrew paths are tried first). Standard library only.
"""

import array
import json
import math
import os
import re
import shutil
import subprocess
import sys
import wave
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
FFMPEG = "/opt/homebrew/bin/ffmpeg" if os.path.exists("/opt/homebrew/bin/ffmpeg") else shutil.which("ffmpeg")
FFPROBE = "/opt/homebrew/bin/ffprobe" if os.path.exists("/opt/homebrew/bin/ffprobe") else shutil.which("ffprobe")
FPS = 25
RATE = 44100
# Keep in step with `allSeries` in story.ts. Used when timeline.json predates the
# series field: then the number decides (1-19 setup, 21-39 using).
SERIES = {"setup": "Setting up DOSA for a new company", "using": "Using DOSA day to day"}

LOUDNESS = {"I": -16.0, "TP": -2.0, "LRA": 11.0}
PRE_FILTERS = "highpass=f=80,acompressor=threshold=0.125:ratio=2.5:attack=15:release=250:makeup=1.6"


def run(args, **kw):
    return subprocess.run(args, check=True, capture_output=True, text=True, **kw)


def frames(video, w=32, h=20, start=None, dur=None):
    """Yields (index, (r, g, b) mean) for each frame, sampled at FPS."""
    args = [FFMPEG, "-hide_banner", "-loglevel", "error"]
    if start is not None:
        args += ["-ss", f"{start:.3f}"]
    args += ["-i", str(video)]
    if dur is not None:
        args += ["-t", f"{dur:.3f}"]
    args += ["-vf", f"fps={FPS},scale={w}:{h}", "-f", "rawvideo", "-pix_fmt", "rgb24", "-"]
    p = subprocess.Popen(args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    size = w * h * 3
    n = w * h
    try:
        i = 0
        while True:
            buf = p.stdout.read(size)
            if len(buf) < size:
                break
            yield i, (sum(buf[0::3]) / n, sum(buf[1::3]) / n, sum(buf[2::3]) / n)
            i += 1
    finally:  # also when the caller stops early
        p.stdout.close()
        p.kill()
        p.wait()


def find_flash(video):
    """First and last+1 frame index of the magenta sync flash."""
    on = None
    for i, (r, g, b) in frames(video):
        magenta = r > 200 and g < 70 and b > 200
        if on is None and magenta:
            on = i
        elif on is not None and not magenta:
            return on, i
        if on is None and i > FPS * 30:
            break
    sys.exit(f"no sync flash found in {video}")


def place_narration(lines, t_zero, length, out):
    """Writes a mono 44.1 kHz track of digital silence with each clip at its time."""
    track = array.array("h", bytes(2 * int(math.ceil(length * RATE))))
    for line in lines:
        with wave.open(line["wav"], "rb") as w:
            if w.getframerate() != RATE or w.getnchannels() != 1 or w.getsampwidth() != 2:
                sys.exit(f"unexpected clip format: {line['wav']}")
            clip = array.array("h", w.readframes(w.getnframes()))
        at = int(round((line["at"] - t_zero) * RATE))
        if at < 0 or at + len(clip) > len(track):
            sys.exit(f"clip outside the video: {line['text'][:40]}")
        track[at:at + len(clip)] = clip
    with wave.open(str(out), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(RATE)
        w.writeframes(track.tobytes())


def master(raw, out):
    """Two-pass loudnorm after high-pass and compression. Returns the first pass's measurement."""
    target = f"I={LOUDNESS['I']}:TP={LOUDNESS['TP']}:LRA={LOUDNESS['LRA']}"
    err = run([FFMPEG, "-hide_banner", "-i", str(raw), "-af", f"{PRE_FILTERS},loudnorm={target}:print_format=json",
               "-f", "null", "-"]).stderr
    m = json.loads(err[err.rindex("{"):err.rindex("}") + 1])
    second = (f"{PRE_FILTERS},loudnorm={target}:linear=true:measured_I={m['input_i']}:measured_TP={m['input_tp']}"
              f":measured_LRA={m['input_lra']}:measured_thresh={m['input_thresh']}:offset={m['target_offset']},aresample=48000")
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(raw), "-af", second,
         "-ar", "48000", "-c:a", "pcm_s16le", str(out)])
    return m


def vtt_time(t):
    h, rem = divmod(max(t, 0.0), 3600)
    m, s = divmod(rem, 60)
    return f"{int(h):02d}:{int(m):02d}:{s:06.3f}"


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    slug = sys.argv[1]
    run_dir = REPO / "output/tutorials/runs" / slug
    video = run_dir / "video.webm"
    tl = json.loads((run_dir / "timeline.json").read_text())
    out_dir = REPO / "output/tutorials/videos"
    out_dir.mkdir(parents=True, exist_ok=True)

    # 1. Sync.
    i_on, i_off = find_flash(video)
    offsets = [i_on / FPS - tl["flash"]["on"], i_off / FPS - tl["flash"]["off"]]
    offset = sum(offsets) / 2
    t_zero = tl["flash"]["off"]  # engine time of output 0:00
    start = t_zero + offset  # video time of output 0:00
    length = tl["end"] - t_zero
    print(f"sync: flash frames {i_on}-{i_off}, offsets {offsets[0]:.3f}/{offsets[1]:.3f} s (spread {abs(offsets[0] - offsets[1]) * 1000:.0f} ms)")

    # 2-3. Narration track and master.
    raw = run_dir / "narration-raw.wav"
    mastered = run_dir / "narration-master.wav"
    place_narration(tl["lines"], t_zero, length, raw)
    m = master(raw, mastered)
    print(f"loudnorm pass 1: input {m['input_i']} LUFS, {m['input_tp']} dBTP; offset {m['target_offset']} dB")

    # 4. Encode.
    mp4 = out_dir / f"{slug}.mp4"
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error",
         "-ss", f"{start:.3f}", "-i", str(video), "-i", str(mastered),
         "-map", "0:v", "-map", "1:a", "-t", f"{length:.3f}",
         "-vf", f"fps={FPS}", "-c:v", "libx264", "-preset", "medium", "-crf", "20", "-pix_fmt", "yuv420p",
         "-c:a", "aac", "-b:a", "160k", "-ar", "48000", "-movflags", "+faststart", str(mp4)])

    cues = []
    lines = tl["lines"]
    for k, line in enumerate(lines):
        a = line["at"] - t_zero
        b = a + line["dur"] + 0.4
        if k + 1 < len(lines):
            b = min(b, lines[k + 1]["at"] - t_zero - 0.05)
        cues.append(f"{k + 1}\n{vtt_time(a)} --> {vtt_time(b)}\n{line['text']}\n")
    (out_dir / f"{slug}.vtt").write_text("WEBVTT\n\n" + "\n".join(cues), encoding="utf-8")

    poster_at = min(3.0, length / 2)
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-ss", f"{poster_at:.2f}", "-i", str(mp4),
         "-frames:v", "1", "-q:v", "3", str(out_dir / f"{slug}.jpg")])

    duration = float(run([FFPROBE, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(mp4)]).stdout)
    rel = lambda t: round(t - t_zero, 3)
    chapters = [{"title": "Introduction" if s["n"] == 0 else s["title"], "start": max(0.0, rel(s["start"]))} for s in tl["scenes"]]
    key = tl.get("series") or ("setup" if 1 <= tl["number"] <= 19 else "using" if 21 <= tl["number"] <= 39 else None)
    if key not in SERIES:
        sys.exit(f"video {tl['number']} is in no series (timeline.json series: {tl.get('series')!r})")
    meta = {
        "series": key,
        "seriesTitle": tl.get("seriesTitle") or SERIES[key],
        "number": tl["number"],
        "slug": slug,
        "title": tl["title"],
        "summary": tl["summary"],
        "bullets": tl["bullets"],
        "recap": tl["recap"],
        "next": tl["next"],
        "duration": round(duration, 2),
        "chapters": chapters,
        "transitions": [{k: (rel(v) if isinstance(v, (int, float)) else v) for k, v in t.items()} for t in tl["transitions"]],
        "sentences": len(lines),
        "sentenceGap": tl["sentenceGap"],
        "beatGap": tl["beatGap"],
        "loudnessTarget": {"integratedLUFS": LOUDNESS["I"], "truePeakDBTP": LOUDNESS["TP"]},
        "files": {"video": mp4.name, "captions": f"{slug}.vtt", "poster": f"{slug}.jpg"},
    }
    (out_dir / f"{slug}.json").write_text(json.dumps(meta, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"{mp4}  {duration:.1f} s ({int(duration // 60)}:{duration % 60:04.1f}), {len(lines)} sentences, {len(chapters)} chapters")

    # 5. Ambience.
    sys.stdout.flush()
    subprocess.run([sys.executable, str(Path(__file__).with_name("add-ambience.py")), str(mp4), str(run_dir)], check=True)


if __name__ == "__main__":
    main()
