# Narrated demo videos

A demo spec drives the real app in one 1280×800 window, shows a caption bar,
speaks each caption with ElevenLabs text-to-speech and logs when each one
starts (`narration.ts`). `make-video.py` lays that voice under Playwright's
video. Needs macOS (`afinfo`), python3, ffmpeg and ffprobe.

## Narration voice

Each caption is sent to ElevenLabs' text-to-speech API
(`POST /v1/text-to-speech/{voice_id}`, model `eleven_multilingual_v2`) and
saved as `cue-NN.mp3`; `afinfo` reads its real length so the caption stays up
until the voice ends. Set `ELEVENLABS_API_KEY` and `ELEVENLABS_VOICE_ID` in the
repo-root `.env` (gitignored, loaded by `narration.ts`) or in the environment.
If either is missing, or ElevenLabs refuses a request, the demo stops with the
reason; there is no offline fallback. Each recording spends API characters.

## A video for a new CR or bug

1. Copy `requester-name-demo.spec.ts` to `<name>-demo.spec.ts`. Keep the shape:
   people made by the admin in an unrecorded context, `narrator.start()` first,
   `caption(page, step, text)` for each beat, `narrator.save()` last. Give the
   `Narrator` a new slug, e.g. `new Narrator('cr-03-whatever', runId)`.
2. Record (port 4197 keeps it off the e2e server and database):

   ```sh
   FERVID_E2E_PORT=4197 npx playwright test -c tests/demo/playwright.demo.config.ts tests/demo/<name>-demo.spec.ts
   ```

3. Build the MP4:

   ```sh
   python3 tests/demo/make-video.py \
     "$(find output/playwright/demo -path '*<name>-demo*' -name video.webm)" \
     output/playwright/demo/<slug>/narration/cues.json \
     output/demo-videos/<CR-NN-title>-demo.mp4
   ```

4. Open the three PNGs in `output/demo-videos/<CR-NN-title>-demo-frames/`; the
   caption on screen should be the cue text printed beside each frame.

Every run wipes `output/playwright/demo/`, so build the MP4 before recording
the next spec. `output/demo-videos/` is never wiped.
