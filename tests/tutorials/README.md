# Tutorial videos: *Setting up DOSA for a new company* and *Using DOSA day to day*

Two series of narrated videos. *Setting up DOSA for a new company* (videos 01–08) is for project
managers and business analysts who set up DOSA for a new company. *Using DOSA day to day*
(videos 21–28) is for the people who use it once it is set up. The setup series follows one fictional
company, **Sunrise Infra Projects Pvt Ltd**, from an empty system to its first paid request. This folder holds the shared pipeline and one spec per
video; the finished files go to `output/tutorials/videos/`.

| File | What it is |
|---|---|
| `story.ts` | The company: people, roles, projects, heads, budgets, vendors, settings, the first request. **The only place story values live.** |
| `state.ts` | `companyAfter(page, n)`: builds, off camera, the company as video *n* left it. |
| `serve.sh` | Starts a server on a port with a brand-new, empty company (only Priya Sharma, the first admin). |
| `playwright.tutorials.config.ts` | Port from `FERVID_TUTORIAL_PORT` (default 4221), its own database, never reused. |
| `tutorial.ts` | The engine: `defineTutorial`, `say(...)`, `act(...)`, and the `Tut` helpers (cursor, typing, rings, cards). |
| `overlay.ts`, `cards.ts` | What is drawn over the app: cursor, captions, chapter label, rings; title, transition, list and closing cards. |
| `voice.ts` | ElevenLabs narration: pronunciation, per-sentence synthesis with context, cache, trimming. |
| `make-tutorial.py` | Post-production: sync, narration track, audio master, MP4, VTT, poster, JSON, then `add-ambience.py`. |
| `add-ambience.py` | Music bed and room tone under the narration; keeps the narration-only stems. Re-runnable on its own. |
| `check-video.py` | Measures the finished MP4 and its voice stem; exits 1 on failure. |
| `record.sh` | Record → build → check, in one command. |
| `scripts/NN-*.md` | The script of each video (scenes, narration, actions, facts checked). Write it first. |
| `NN-*.spec.ts` | One video. |

## Making video N

1. **Read** `story.ts`, `scripts/01-welcome.md` and `01-welcome.spec.ts`. Check every screen you
   will show in the running app (`tests/tutorials/serve.sh 4231`, sign in as Priya with
   `story.admin.firstPassword`, or run `companyAfter` first). Use the app's on-screen labels exactly.
   `docs/manual/` explains the screens, but the running app wins where they differ (for example the
   menu says *All requests*, not *My requests*).
2. **Write the script** `scripts/NN-<name>.md`: scene list, every narration line, the action between
   lines, the starting and ending state, and the facts you checked.
3. **Write the spec** `NN-<name>.spec.ts` with `defineTutorial({...})`:
   - `setup: (page) => companyAfter(page, N - 1)` puts the company in place off camera (sign-in is
     part of it; the page is left signed in as Priya). Record your on-camera sign-in with
     `admin.password` (video 1 changed it from `firstPassword`).
   - `startUrl` is the page under the title card (default `/login`).
   - `series: 'setup' | 'using'` puts the video in a series (`allSeries` in `story.ts`). Without it the
     number decides: 1–19 `setup`, 21–39 `using`. The series title goes on the title card, the recap
     card and into the video's JSON (`"series"`: the key, `"seriesTitle"`: the title). On screen a
     video is numbered by its place in its series: video 21 is shown as *Video 1 of 8*.
   - Each scene: `title`, optional `before` (runs under the transition card: navigate, swap cards),
     and `steps` alternating `say('sentence', 'sentence')` and `act(async (t) => …)`.
   - In `act`, use `t.click`, `t.type`, `t.select`, `t.moveTo`, `t.scrollTo`, `t.ring` / `t.unring`,
     `t.showPanel(listCard(...))` / `t.hidePanel()`, `t.goto` (only under a card), `t.page` for asserts.
4. **If your video changes the company**, make sure `state.ts` `afterVideoN` does exactly what your
   video does on camera, with the values from `story.ts`, so later videos start from the same state.
   It already exists for videos 1–7; adjust it rather than diverge from it.
5. **Record, build and check** on a port of your own (4221–4229; never 4173, 4197 or 4301–4310):

   ```sh
   tests/tutorials/record.sh NN-<name> 4223
   ```

   Equivalent steps:

   ```sh
   FERVID_TUTORIAL_PORT=4223 npx playwright test -c tests/tutorials/playwright.tutorials.config.ts tests/tutorials/NN-<name>.spec.ts
   python3 tests/tutorials/make-tutorial.py <slug>   # ends by running add-ambience.py
   python3 tests/tutorials/check-video.py output/tutorials/videos/<slug>.mp4
   ```

   To redo only the music and room tone of a finished video (no re-recording, no video re-encode):

   ```sh
   python3 tests/tutorials/add-ambience.py output/tutorials/videos/<slug>.mp4
   ```

6. **Look at frames.** `check-video.py` cannot judge pictures. Extract a few and open them:

   ```sh
   ffmpeg -ss 12 -i output/tutorials/videos/<slug>.mp4 -frames:v 1 /tmp/f12.png
   ```

   Check that the caption is the line being spoken, the cursor is visible, the page is styled, and no
   name looks like test data.

Recording takes real time (a 5-minute video takes about 5 minutes) and needs nothing else running
on the same port. Different ports record in parallel: each has its own server, database
(`output/tutorials/runtime/<port>/`) and Playwright output (`output/tutorials/playwright-<port>/`).
A run's raw files are in `output/tutorials/runs/<slug>/`.

## Narration rules

- Plain, warm, second person, short sentences, Indian English. No technical words (database, server,
  permission scope, seed…). Say *what they can see*, *the settings page*.
- Explain **why** a step matters for the company, not only what to click.
- Rhythm: say what we are about to do → `act` → say what changed. The engine never starts an `act`
  until the narration before it has finished, and never speaks during an `act`.
- Each `say()` is one beat; each sentence in it is its own caption and its own clip.
- Written form in the captions, spoken form for the voice: `₹1,85,000` is said "one lakh eighty-five
  thousand rupees", `TDS` "T. D. S.", `SIP-2026-00001` "S I P twenty twenty-six, number one",
  `e.g.` "for example". Add to `WORDS` in `voice.ts` when a new word is misread; it only changes the
  audio.
- Aim for 3–6 minutes (the check fails outside 180–360 s): about 450–600 words of narration.

## Timing (all enforced by the engine and measured by `check-video.py` on the voice stem)

| | |
|---|---|
| Between sentences in one `say` | 0.45 s with no narration (`SENTENCE_GAP`); the music bed and room tone carry on under it |
| Between `say` steps | at least 1.0 s (`BEAT_GAP`) |
| Scene transition | card fades in 0.35 s, fully up 1.6 s (`CURTAIN_HOLD`), fades out 0.35 s; no narration from 0.5 s before to 0.6 s after. Check: card up ≥ 1.5 s and silence ≥ 1.5 s covering it. |
| Cursor | glides 0.5–1.15 s to each target, ripple on click |
| Typing | 70–140 ms per character (fixed pseudo-random sequence) |

## Voice

ElevenLabs `POST /v1/text-to-speech/{voice_id}`, `output_format=mp3_44100_128`, model
`eleven_multilingual_v2`, voice from `ELEVENLABS_VOICE_ID` in the repo-root `.env` (with
`ELEVENLABS_API_KEY`; never print it). Parameters checked against
<https://elevenlabs.io/docs/api-reference/text-to-speech/convert> on 2026-11-30: `previous_text` and
`next_text` (continuity), `seed`, and `voice_settings`.

| Setting | Value | Why |
|---|---|---|
| `stability` | 0.55 | Slightly above the default 0.5: a video is 60+ separate clips, and steadier delivery keeps them sounding like one take. (Rationale; not A/B-measured.) |
| `similarity_boost` | 0.78 | Just above the default 0.75, to stay close to the chosen voice. (Rationale.) |
| `style` | 0.12 | A little warmth over the default 0; kept low because style exaggeration varies clip to clip. (Rationale.) |
| `use_speaker_boost` | true | The API default; kept explicit. |
| `speed` | 0.93 | Measured: 0.95 gave about 153 words a minute and 0.92 about 143 (one long sentence slowed to 130). 0.93 sits near 147, unhurried for non-technical viewers following the screen. |
| `seed` | 20261130 | Repeatable takes as far as the API allows. |

Each sentence is one request, with the sentences before and after sent as `previous_text` /
`next_text`, so the voice carries on naturally from clip to clip. Each clip is trimmed to exactly
60 ms of silence at each end (the tail trim ignores blips shorter than 80 ms), so every pause in the
video is one the engine made.

**Cache:** `output/tutorials/tts-cache/<hash>.mp3`, keyed by the spoken text, its neighbours, model,
voice, settings, seed and format. Changing one sentence re-synthesises it and its two neighbours only.
Every paid request is logged with its character count in `output/tutorials/tts-usage.jsonl`.

**Master** (`make-tutorial.py`, identical for every video): clips placed on a track of true digital
silence → high-pass 80 Hz → compressor (threshold −18 dB, ratio 2.5) → two-pass `loudnorm` (linear)
to −16 LUFS integrated, true peak −2 dBTP. This is the voice stem; `add-ambience.py` then mixes the
music bed and room tone under it (next section).

## Music bed and room tone (`add-ambience.py`)

Without them every pause was pure digital silence, which sounds like the audio dropped out.

**Music: synthesised, not licensed.** The ElevenLabs Music API (`POST /v1/music`, checked against
<https://elevenlabs.io/docs/api-reference/music/compose> on 2026-11-30) refused this account's key:
*missing the permission music_generation*. Its terms would also be a question for a company video: the
music terms (<https://elevenlabs.io/music-terms>) limit Free to Pro plans to individual use. So the bed
is synthesised by ffmpeg in `add-ambience.py` (`build_pad`) from sine tones: eight slow chords in D major,
12 s each, 7 s cross-fades, detuned pairs for movement, low-passed, light echo reverb, slow tremolo and
a slow compressor to even out the chords. No samples, no third-party audio, so nothing to license or
credit. Every frequency is a multiple of 1/96 Hz, so the 96 s pattern loops sample-exactly. It is
built once and cached as `output/tutorials/music/ambient-pad-v1.wav` (420 s, −20 LUFS); the same file
goes under all eight videos. Delete it to rebuild it (about a minute). (ffmpeg's `chorus` filter was
tried and dropped: it adds faint broadband clicks visible on a spectrogram.)

**Room tone, not white noise.** White noise has equal energy per hertz, so most of it sits in the top
octaves and is heard as hiss. Pink noise (equal energy per octave) low-passed at 5 kHz sounds like
the air of a quiet room. At −58 dBFS RMS it is not heard as a sound; it only takes away the "dead air"
edge when the music is at its quietest.

| Layer | Setting | Measured on all eight videos |
|---|---|---|
| Speech | unchanged | short-term −16.4 to −16.7 LUFS (median while speaking) |
| Music under speech | pad −15.5 dB, ducked by `sidechaincompress` keyed on the voice (threshold 0.056, ratio 1.5, knee 6, attack 150 ms, release 1 s, RMS) | −39.7 to −39.9 LUFS momentary, 23.0–23.5 LU below the speech |
| Music in sentence pauses | the ducker releases slowly, so the bed rises gently | median −35.4 to −35.9, loudest −33.0 to −33.4 LUFS: 16.4–17.0 LU below the speech |
| Music under the cards | +3.5 dB swell, 0.8 s ramps, over the title, transition and closing cards | median −31.9 to −32.9, loudest −29.6 to −31.2 LUFS |
| Room tone | pink noise, 40 Hz–5 kHz, constant | −57.8 to −57.9 dBFS RMS |
| Fades | music in over 2 s, out over 3 s | |

**Master:** voice + music + room → two-pass `loudnorm` to −16 LUFS integrated, true peak −2 dBTP, in
linear mode only (one fixed gain; the script refuses if loudnorm would fall back to dynamic). The bed in
the pauses widens the loudness range, and loudnorm refuses linear mode when the range is above its LRA
target, so the second pass sets the LRA target just above the measured range. AAC 160 kb/s, 48 kHz,
stereo (the voice is centred). The video stream is copied, not re-encoded. Check: −16 ± 1 LUFS, true
peak ≤ −1.5 dBTP.

**Stems** (in `output/tutorials/videos/stems/`): `<slug>-nomusic.mp4` is the video as it was before the
music (to revert: move it back over `<slug>.mp4`); `<slug>-voice.m4a` is its audio, narration only. The
final MP4 is tagged `comment=fervid-ambience-v1`, so running `add-ambience.py` again rebuilds from the
stem instead of adding music twice; a fresh `make-tutorial.py` output has no tag and becomes the new stem.

**Checks** (`check-video.py`): silences (sentence gaps, no narration under each transition card) are
measured on the voice stem, because the mix is never silent. Loudness is measured on the mix. The mix in
every sentence pause must be ≥ 15 LU below the speech's short-term loudness and above −70 LUFS (no dead
air); under each transition card it must be above −60 LUFS and ≥ 10 LU below the speech. To try a
different level without touching the real file: `add-ambience.py <mp4> --music-gain 10 --out /tmp/x.mp4`,
then `check-video.py /tmp/x.mp4 --voice-stem output/tutorials/videos/stems/<slug>-voice.m4a` (+10 dB fails
the pause and card checks).

## Outputs (per video, in `output/tutorials/videos/`)

`<slug>.mp4` (H.264 yuv420p, AAC stereo with music bed, faststart, 1280×800, 25 fps), `<slug>.vtt` (captions, same text as
on screen), `<slug>.jpg` (poster, the title card), `<slug>.json` (title, summary, bullets, recap,
duration, chapters with start times, transitions, sentence count) for the hub page, and
`stems/<slug>-nomusic.mp4`, `stems/<slug>-voice.m4a` (see above).

## Gotchas

- **Never reuse a server.** The config sets `reuseExistingServer: false` so every run starts from the
  empty company; if the port is busy, Playwright refuses to start. Stop the stray server
  (`pkill -f fervid-server-<port>`).
- `--seed` also makes three sample projects; `serve.sh` seeds, deletes them, and serves **without**
  `--seed` (seeding again on an empty company would put them back).
- The only way to change your own password is Users → Edit → *Reset password*, and saving it signs
  you out. Sign-in then returns to the page you were on, not Home.
- The admin's sidebar is taller than the 800 px window; `t.scrollTo` a group to show Masters/Admin.
- `require_attachments` is on in the story's rules (video 2), so video 8's request needs a document
  or an exception reason. Use `validProofPdf` from `tests/e2e/fixtures.ts` for a file to attach.
- Mail: the app refuses any mail server the operator has not allowed; `serve.sh` allows
  `smtp.sunriseinfra.example` (story value) through `FERVID_SMTP_ALLOWED_HOSTS`. Nothing is actually
  sent from the recording server; a *Send test email* will fail, so do not show one succeeding.
- `afterVideo5` locks **last month** (with `story.lockReason`), as video 5 does on camera. This month and
  later stay open: video 8 pays today, and a locked month refuses payments. Never lock this month or a
  month a later video dates a payment in.
- The tutorial config records its own browser window (`tutorial.ts`), so Playwright's `video` option
  is off; the raw `video.webm` lands in `output/tutorials/runs/<slug>/`.
