#!/usr/bin/env python3
"""Lay a narrated demo's voice cues under its Playwright video.

    python3 tests/demo/make-video.py <video.webm> <cues.json> <output.mp4>

cues.json is written by tests/demo/narration.ts: {"bodyMs": N, "cues": [{"at",
"file", "dur", "text"}]}, where "at" is seconds from the start of the test body.
The video also holds the browser start-up before the body, so the body begins
at offset = video duration - bodyMs/1000. The output is trimmed to 3 s before
the first cue, each cue is delayed to its place, and the cues are mixed without
normalising (they never overlap). Three spot-check frames (at cues n/3, 2n/3
and the last, +0.8 s) go to <output>-frames/ so the caption on screen can be
compared with the cue spoken at that moment.

Needs ffmpeg and ffprobe on PATH. Standard library only.
"""

import json
import re
import subprocess
import sys
from pathlib import Path


def run(args):
    return subprocess.run(args, check=True, capture_output=True, text=True)


def decoded_duration(path):
    """Playwright's webm has no duration header, so decode it and read the last time=."""
    out = subprocess.run(
        ["ffmpeg", "-hide_banner", "-i", str(path), "-f", "null", "-"],
        capture_output=True, text=True,
    ).stderr
    times = re.findall(r"time=(\d+):(\d+):([\d.]+)", out)
    if not times:
        sys.exit(f"could not read the duration of {path}")
    h, m, s = times[-1]
    return int(h) * 3600 + int(m) * 60 + float(s)


def main():
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    video, cues_path, output = (Path(a).resolve() for a in sys.argv[1:])
    data = json.loads(cues_path.read_text())
    cues = data["cues"]
    if not cues:
        sys.exit("cues.json has no cues")

    duration = decoded_duration(video)
    offset = duration - data["bodyMs"] / 1000
    start = max(0.0, offset + cues[0]["at"] - 3)
    place = [offset + c["at"] - start for c in cues]  # each cue's time in the output

    args = ["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-ss", f"{start:.3f}", "-i", str(video)]
    for c in cues:
        args += ["-i", c["file"]]
    chains = [f"[{i + 1}:a]adelay=delays={round(t * 1000)}:all=1[a{i}]" for i, t in enumerate(place)]
    mix = "".join(f"[a{i}]" for i in range(len(cues))) + f"amix=inputs={len(cues)}:normalize=0[aout]"
    args += [
        "-filter_complex", ";".join(chains + [mix]),
        "-map", "0:v", "-map", "[aout]",
        "-c:v", "libx264", "-crf", "22", "-pix_fmt", "yuv420p",
        "-c:a", "aac", "-b:a", "160k",
        str(output),
    ]
    output.parent.mkdir(parents=True, exist_ok=True)
    run(args)

    frames = output.parent / f"{output.stem}-frames"
    frames.mkdir(exist_ok=True)
    n = len(cues)
    for i in sorted({n // 3, (2 * n) // 3, n - 1}):
        t = place[i] + 0.8
        png = frames / f"cue-{i:02d}-at-{t:06.1f}s.png"
        run(["ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-ss", f"{t:.3f}", "-i", str(output),
             "-frames:v", "1", str(png)])
        print(f"frame {png}\n  cue {i}: {cues[i].get('text', '(no text logged)')}")

    final = float(run(["ffprobe", "-v", "error", "-show_entries", "format=duration",
                       "-of", "default=nw=1:nk=1", str(output)]).stdout.strip())
    print(f"{output}  {final:.1f}s ({int(final // 60)}:{final % 60:04.1f})")


if __name__ == "__main__":
    main()
