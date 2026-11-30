#!/usr/bin/env python3
"""Adds a soft music bed and a quiet room tone under a finished tutorial.

    python3 tests/tutorials/add-ambience.py output/tutorials/videos/<slug>.mp4 [<run dir>]
        [--music-gain DB] [--out PATH]

make-tutorial.py runs it as its last step; run it alone to redo only the audio.
The run dir defaults to output/tutorials/runs/<slug>/; its narration-master.wav
(the lossless voice master) is the voice.

Files, beside the video in output/tutorials/videos/stems/:
  <slug>-nomusic.mp4  the video as make-tutorial.py wrote it (moved here once; revert
                      by moving it back)
  <slug>-voice.m4a    its narration-only audio, copied without re-encoding; what
                      check-video.py measures silences on
The final video replaces <slug>.mp4 (video stream copied, not re-encoded) and is
tagged comment=fervid-ambience-v1, so running this again rebuilds from the stem
instead of mixing music twice. A fresh make-tutorial.py output has no tag and
becomes the new -nomusic stem.

Mix (same for every video):
  music  output/tutorials/music/ambient-pad-v1.wav, synthesised here once and cached
         (build_pad): eight slow chords, 12 s each, cross-faded, detuned sine pairs,
         low-passed, light echo reverb and tremolo, slow-compressed, -20 LUFS. BED_DB
         below that, swelling SWELL_DB over the title, transition and closing cards, ducked under
         the voice by sidechaincompress, fade in 2 s, fade out 3 s.
  room   pink noise, low-passed at 5 kHz, ROOM_DBFS RMS, constant.
  master two-pass loudnorm (linear: one fixed gain) to -16 LUFS, true peak -2 dBTP, AAC 160 kb/s
         48 kHz, stereo.

--music-gain DB adds DB to the music (tests only); --out PATH writes there and leaves
<slug>.mp4 where it is.
"""

import importlib.util
import json
import math
import os
import re
import shutil
import statistics
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
FFMPEG = "/opt/homebrew/bin/ffmpeg" if os.path.exists("/opt/homebrew/bin/ffmpeg") else shutil.which("ffmpeg")
FFPROBE = "/opt/homebrew/bin/ffprobe" if os.path.exists("/opt/homebrew/bin/ffprobe") else shutil.which("ffprobe")

_spec = importlib.util.spec_from_file_location("check_video", Path(__file__).with_name("check-video.py"))
ca = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(ca)

TAG = "fervid-ambience-v1"
RATE = 48000
PAD = REPO / "output/tutorials/music/ambient-pad-v1.wav"
PAD_SECONDS = 420  # longest allowed video is 360 s
PAD_LUFS = -20.0
BED_DB = -15.5  # music gain: pad at -20 LUFS -> about -35.5 LUFS before ducking
SWELL_DB = 3.5  # extra over the cards
SWELL_RAMP = 0.8  # s
ROOM_DBFS = -58.0  # RMS before the master (which moves it by well under 1 dB)
DUCK = "sidechaincompress=threshold=0.056:ratio=1.5:knee=6:attack=150:release=1000:detection=rms"
LOUDNESS = "I=-16:TP=-2:LRA=11"
FADE_IN, FADE_OUT = 2.0, 3.0

# The pad: (bass, [chord tones]) in Hz, D major: Dmaj9, Bm(add9), G(add9), A(sus2), Em9, Gmaj7, D/F#(add9), Asus4.
CHORDS = [(73.42, [146.83, 220.00, 277.18, 329.63, 369.99]),
          (61.74, [185.00, 220.00, 277.18, 293.66]),
          (98.00, [146.83, 246.94, 293.66, 369.99]),
          (110.0, [164.81, 220.00, 246.94, 329.63]),
          (82.41, [196.00, 246.94, 293.66, 369.99]),
          (98.00, [220.00, 246.94, 293.66, 369.99]),
          (92.50, [220.00, 293.66, 329.63, 369.99]),
          (110.0, [164.81, 220.00, 293.66, 329.63])]
CHORD_SECONDS = 12.0
CROSSFADE = 0.3  # half-width, in chords: 7.2 s smoothstep cross-fade between chords


def run(args):
    return subprocess.run(args, check=True, capture_output=True, text=True)


def duration_of(path, stream="a:0"):
    return float(run([FFPROBE, "-v", "error", "-select_streams", stream, "-show_entries", "stream=duration",
                      "-of", "csv=p=0", str(path)]).stdout.strip())


def integrated(path):
    err = run([FFMPEG, "-hide_banner", "-nostats", "-i", str(path), "-vn", "-af", "ebur128", "-f", "null", "-"]).stderr
    return float(re.search(r"I:\s+(-?[\d.]+) LUFS", err[err.rfind("Summary:"):]).group(1))


def rms_dbfs(path):
    err = run([FFMPEG, "-hide_banner", "-nostats", "-i", str(path), "-af",
               "astats=measure_perchannel=none:measure_overall=RMS_level", "-f", "null", "-"]).stderr
    return float(re.findall(r"RMS level dB: (-?[\d.]+|-inf)", err)[-1])


def build_pad(tmp):
    """Synthesises the music bed once. Every frequency is a multiple of 1/period, so the
    96 s base loops sample-exactly; reverb and tremolo run after looping, so no seams."""
    period = CHORD_SECONDS * len(CHORDS)
    q = lambda f: round(f * period) / period
    n = len(CHORDS)

    def channel(sign):  # left and right detune in opposite directions for width
        parts = [f"st(1,mod(t,{period})/{CHORD_SECONDS});st(9,0)"]
        for k, (bass, notes) in enumerate(CHORDS):
            tones = [f"0.7*sin({2 * math.pi * q(bass):.6f}*t)"]
            for j, f in enumerate(notes):
                tones.append(f"sin({2 * math.pi * q(f):.6f}*t)+0.8*sin({2 * math.pi * q(f * (1 + sign * 0.0022)):.6f}*t+{1.1 + j * 0.7:.2f})"
                             f"+0.12*sin({4 * math.pi * q(f):.6f}*t)")
            parts.append(f"st(2,mod(ld(1)-{k + 0.5}+{n},{n}));st(2,min(ld(2),{n}-ld(2)));"
                         f"st(2,clip(({0.5 + CROSSFADE}-ld(2))/{2 * CROSSFADE},0,1));"
                         f"st(9,ld(9)+ld(2)*ld(2)*(3-2*ld(2))*({'+'.join(tones)}))")
        parts.append("0.05*ld(9)")
        return ";".join(parts)

    graph = tmp / "pad.fc"
    graph.write_text(f"aevalsrc=exprs='{channel(1)}|{channel(-1)}':s={RATE}:d={period}[o]")
    base = tmp / "pad-base.wav"
    print(f"synthesising the music bed ({period:.0f} s loop; about 40 s)...")
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-/filter_complex", str(graph), "-map", "[o]",
         "-c:a", "pcm_f32le", str(base)])
    shaped = tmp / "pad-shaped.wav"
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-stream_loop", str(math.ceil(PAD_SECONDS / period)), "-i", str(base),
         "-t", str(PAD_SECONDS), "-af",
         "highpass=f=55,lowpass=f=2400,lowpass=f=4000,"
         "aecho=0.8:0.6:73|131|197|283|409|577:0.32|0.27|0.22|0.17|0.12|0.08,tremolo=f=0.12:d=0.1",
         "-c:a", "pcm_f32le", str(shaped)])
    # A slow compressor (no pumping on a pad) evens out the chords: some are denser than others.
    even = tmp / "pad-even.wav"
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(shaped), "-af",
         f"volume={PAD_LUFS - integrated(shaped):.2f}dB,"
         "acompressor=threshold=-24dB:ratio=4:attack=800:release=2500:knee=4:detection=rms:makeup=1",
         "-c:a", "pcm_f32le", str(even)])
    PAD.parent.mkdir(parents=True, exist_ok=True)
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(even), "-af", f"volume={PAD_LUFS - integrated(even):.2f}dB",
         "-ar", str(RATE), "-c:a", "pcm_s16le", str(PAD)])


def room_gain(tmp):
    """dB that brings the filtered pink noise to ROOM_DBFS RMS."""
    probe = tmp / "room-probe.wav"
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", ROOM_SRC.format(d=30),
         "-af", f"{ROOM_FILTER},aformat=channel_layouts=stereo", "-c:a", "pcm_f32le", str(probe)])
    return ROOM_DBFS - rms_dbfs(probe)


ROOM_SRC = f"anoisesrc=color=pink:seed=20261130:amplitude=0.5:sample_rate={RATE}:duration={{d}}"
ROOM_FILTER = "highpass=f=40,lowpass=f=5000,lowpass=f=5000"


def card_windows(voice, transitions, length):
    """(start, end) of the title card, each transition card and the closing card."""
    quiet = ca.silences(voice, 0.5)
    first = quiet[0][1] if quiet and quiet[0][0] <= 0.05 else 0.0
    last = quiet[-1][0] if quiet and quiet[-1][1] >= length - 0.05 else length
    return [(0.0, first)] + [(t["start"] - 0.3, t["end"] + 0.3) for t in transitions] + [(last, length)]


def swell_expr(windows):
    r = SWELL_RAMP
    terms = "+".join(f"clip((t-{a:.3f})/{r},0,1)*clip(({b:.3f}-t)/{r},0,1)" for a, b in windows if b - a > 2 * r)
    return f"pow(10,{SWELL_DB}*({terms})/20)"


def render(out, length, windows, voice_wav, music_gain, rg, parts):
    """Renders the pre-master mix of `parts` (any of voice, music, room) to a float WAV.
    Input 0 is the mono voice master, input 1 the pad."""
    chains, labels = [], []
    if "music" in parts:
        chains.append(f"[0:a]aformat=sample_rates={RATE}:channel_layouts=mono[key]")
        chains.append(f"[1:a]atrim=0:{length:.3f},volume={BED_DB + music_gain:.2f}dB,volume='{swell_expr(windows)}':eval=frame[b]")
        chains.append(f"[b][key]{DUCK},afade=t=in:d={FADE_IN},afade=t=out:st={length - FADE_OUT:.3f}:d={FADE_OUT}[music]")
        labels.append("[music]")
    if "voice" in parts:
        voice_in = "[vsrc]" if "music" in parts else "[0:a]"
        if "music" in parts:  # the voice also keys the ducker
            chains[0] = f"[0:a]aformat=sample_rates={RATE}:channel_layouts=mono,asplit=2[vsrc][key]"
        chains.append(f"{voice_in}aformat=channel_layouts=stereo[voice]")
        labels.insert(0, "[voice]")
    if "room" in parts:
        chains.append(f"{ROOM_SRC.format(d=f'{length:.3f}')},{ROOM_FILTER},volume={rg:.2f}dB,aformat=channel_layouts=stereo[room]")
        labels.append("[room]")
    if len(labels) > 1:
        chains.append(f"{''.join(labels)}amix=inputs={len(labels)}:normalize=0:duration=longest[o]")
    else:
        chains.append(f"{labels[0]}anull[o]")
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(voice_wav), "-i", str(PAD),
         "-filter_complex", ";".join(chains), "-map", "[o]", "-t", f"{length:.3f}", "-ar", str(RATE), "-c:a", "pcm_f32le", str(out)])


def master(pre, out):
    """Two-pass linear loudnorm. Returns the gain it applied in dB."""
    err = run([FFMPEG, "-hide_banner", "-i", str(pre), "-af", f"loudnorm={LOUDNESS}:print_format=json", "-f", "null", "-"]).stderr
    m = json.loads(err[err.rindex("{"):err.rindex("}") + 1])
    # loudnorm refuses linear mode when the measured range exceeds its LRA target. The bed in
    # the pauses widens the range on purpose, and only linear (one fixed gain) is wanted, so the
    # target range is set just above the measured one.
    lra = max(11, math.ceil(float(m["input_lra"])) + 1)
    loud = LOUDNESS.replace("LRA=11", f"LRA={lra}")
    second = (f"loudnorm={loud}:linear=true:measured_I={m['input_i']}:measured_TP={m['input_tp']}:measured_LRA={m['input_lra']}"
              f":measured_thresh={m['input_thresh']}:offset={m['target_offset']}:print_format=json")
    err = run([FFMPEG, "-y", "-hide_banner", "-i", str(pre), "-af", second, "-ar", str(RATE), "-c:a", "pcm_f32le", str(out)]).stderr
    m2 = json.loads(err[err.rindex("{"):err.rindex("}") + 1])
    if m2["normalization_type"] != "linear":
        sys.exit(f"loudnorm fell back to {m2['normalization_type']} normalisation; lower the music")
    return float(m2["output_i"]) - float(m2["input_i"])


def tag_of(mp4):
    out = run([FFPROBE, "-v", "error", "-show_entries", "format_tags=comment", "-of", "csv=p=0", str(mp4)]).stdout.strip()
    return out


def report(tmp, final, length, windows, voice_wav, music_gain, rg, gain, transitions):
    """Measures each layer at its final level (the master's gain applied)."""
    stems = {}
    for name, parts in {"voice": ["voice"], "bed": ["music", "room"], "room": ["room"]}.items():
        pre = tmp / f"{name}-pre.wav"
        render(pre, length, windows, voice_wav, music_gain, rg, parts)
        stems[name] = tmp / f"{name}.wav"
        run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(pre), "-af", f"volume={gain:.3f}dB",
             "-c:a", "pcm_f32le", str(stems[name])])
    vf, bf = ca.loudness_frames(stems["voice"]), ca.loudness_frames(stems["bed"])
    speaking = [k for k, (m, _) in ca.loudness_frames(voice_wav).items() if m > ca.SPEECH_M and k in bf and k in vf]
    speech_st = statistics.median(vf[k][1] for k in speaking)
    under = statistics.median(bf[k][0] for k in speaking)
    _, pauses, cards = ca.analyse(stems["bed"], voice_wav, transitions)
    in_pauses = [m for _, _, ms in pauses for m in ms]
    in_cards = [m for ms in cards for m in ms]
    print("levels (each layer at its final level, LUFS momentary unless noted):")
    print(f"  speech short-term            {speech_st:6.1f} LUFS (median while speaking)")
    print(f"  bed under speech             {under:6.1f}  ({speech_st - under:.1f} LU below speech)")
    print(f"  bed in sentence pauses       {statistics.median(in_pauses):6.1f}  median, {max(in_pauses):.1f} loudest "
          f"({speech_st - max(in_pauses):.1f} LU below speech)")
    print(f"  bed under transition cards   {statistics.median(in_cards):6.1f}  median, {max(in_cards):.1f} loudest")
    print(f"  room tone                    {rms_dbfs(stems['room']):6.1f} dBFS RMS, {integrated(stems['room']):.1f} LUFS integrated")
    print(f"  final mix                    {integrated(final):6.1f} LUFS integrated")


def main():
    args = sys.argv[1:]
    music_gain, out = 0.0, None
    if "--music-gain" in args:
        i = args.index("--music-gain")
        music_gain = float(args[i + 1])
        del args[i:i + 2]
    if "--out" in args:
        i = args.index("--out")
        out = Path(args[i + 1]).resolve()
        del args[i:i + 2]
    if len(args) not in (1, 2):
        sys.exit(__doc__)
    mp4 = Path(args[0]).resolve()
    slug = mp4.stem
    run_dir = Path(args[1]).resolve() if len(args) == 2 else REPO / "output/tutorials/runs" / slug
    voice_wav = run_dir / "narration-master.wav"
    meta = json.loads(mp4.with_suffix(".json").read_text())
    stems = mp4.parent / "stems"
    stems.mkdir(exist_ok=True)
    nomusic, voice_stem = stems / f"{slug}-nomusic.mp4", stems / f"{slug}-voice.m4a"

    if mp4.exists() and tag_of(mp4) != TAG:
        source = mp4  # a fresh make-tutorial.py output: it becomes the -nomusic stem once the mix is done
    elif nomusic.exists():
        source = nomusic  # already has ambience (or a run stopped after the move): rebuild from the stem
    else:
        sys.exit(f"{mp4.name} already has ambience but {nomusic} is missing")
    run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(source), "-vn", "-c:a", "copy", str(voice_stem)])

    length = duration_of(source)
    if abs(duration_of(voice_wav) - length) > 0.05:
        sys.exit(f"{voice_wav} ({duration_of(voice_wav):.3f} s) does not match the video's audio ({length:.3f} s): stale run folder?")
    if abs(integrated(voice_wav) - integrated(voice_stem)) > 0.5:
        sys.exit(f"{voice_wav} is not the narration in {source.name}: stale run folder?")
    if length > PAD_SECONDS:
        sys.exit(f"video is {length:.0f} s; the bed is {PAD_SECONDS} s")

    with tempfile.TemporaryDirectory() as t:
        tmp = Path(t)
        if not PAD.exists():
            build_pad(tmp)
        rg = room_gain(tmp)
        windows = card_windows(voice_wav, meta["transitions"], length)
        pre, mastered = tmp / "mix.wav", tmp / "master.wav"
        render(pre, length, windows, voice_wav, music_gain, rg, ["voice", "music", "room"])
        gain = master(pre, mastered)
        tmp_mp4 = tmp / "final.mp4"
        run([FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", str(source), "-i", str(mastered),
             "-map", "0:v", "-map", "1:a", "-c:v", "copy", "-c:a", "aac", "-b:a", "160k", "-ar", str(RATE),
             "-metadata", f"comment={TAG}", "-movflags", "+faststart", str(tmp_mp4)])
        final = out or mp4
        final.parent.mkdir(parents=True, exist_ok=True)
        if source == mp4 and not out:
            shutil.move(mp4, nomusic)
            print(f"moved the original to {nomusic.relative_to(REPO)}")
        shutil.move(tmp_mp4, final)
        if out:  # check-video.py reads the JSON beside the video
            shutil.copy(mp4.with_suffix(".json"), out.with_suffix(".json"))
        print(f"{final}  master gain {gain:+.2f} dB, music gain {BED_DB + music_gain:+.1f} dB, room gain {rg:+.1f} dB")
        report(tmp, mastered, length, windows, voice_wav, music_gain, rg, gain, meta["transitions"])


if __name__ == "__main__":
    main()
