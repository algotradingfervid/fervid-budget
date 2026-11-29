import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';

/**
 * Shared pieces of the narrated demo recordings (see README.md).
 *
 * Each caption is drawn on the page as a bar, spoken with ElevenLabs text-to-speech,
 * and the page waits for the sentence to finish. The clip's start time is logged to
 * cues.json so make-video.py can lay the voice under the Playwright video.
 *
 * Paths are anchored to the repository root, never to the process's working
 * directory, so a run started from anywhere writes to the same place.
 */

const REPO = path.resolve(__dirname, '../..');

// ELEVENLABS_API_KEY and ELEVENLABS_VOICE_ID come from the environment or the repo-root .env.
const ENV_FILE = path.join(REPO, '.env');
if (fs.existsSync(ENV_FILE)) process.loadEnvFile(ENV_FILE);

// Endpoint's default model: multilingual (Hindi and English), steadiest on narration.
const TTS_MODEL = 'eleven_multilingual_v2';

function requireEnv(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`${name} is not set: add it to ${ENV_FILE} or the environment.`);
  return value;
}

/** ElevenLabs' error message from a failed response, never echoing the key. */
function ttsError(status: number, body: string, key: string): Error {
  let message = body.slice(0, 500);
  try {
    const detail = JSON.parse(body)?.detail;
    if (typeof detail?.message === 'string') message = detail.message;
    else if (Array.isArray(detail)) message = detail.map((d) => d?.msg).join('; ');
    else if (typeof detail === 'string') message = detail;
  } catch {
    // Not JSON: keep the raw text.
  }
  return new Error(`ElevenLabs text-to-speech failed: HTTP ${status}: ${message.split(key).join('[key]')}`);
}

export const pause = (page: Page, ms = 1600) => page.waitForTimeout(ms);

export async function signOut(page: Page) {
  await page.context().clearCookies();
}

export async function scrollTo(page: Page, selector: string) {
  await page.locator(selector).first().scrollIntoViewIfNeeded();
  await pause(page, 900);
}

type Cue = { at: number; file: string; dur: number; text: string };

export class Narrator {
  /** output/playwright/demo/<slug>/narration — one folder per spec. */
  readonly dir: string;
  private t0 = Date.now();
  private readonly cues: Cue[] = [];

  private readonly apiKey = requireEnv('ELEVENLABS_API_KEY');
  private readonly voiceId = requireEnv('ELEVENLABS_VOICE_ID');

  /** `strip` is the run suffix on people's names; it is never spoken. */
  constructor(slug: string, private readonly strip = '') {
    this.dir = path.join(REPO, 'output/playwright/demo', slug, 'narration');
  }

  /** Call as the test body starts: cue times are measured from here. */
  start() {
    this.t0 = Date.now();
  }

  private async speak(text: string): Promise<{ file: string; dur: number }> {
    fs.mkdirSync(this.dir, { recursive: true });
    const file = path.join(this.dir, `cue-${String(this.cues.length).padStart(2, '0')}.mp3`);
    const url =
      `https://api.elevenlabs.io/v1/text-to-speech/${encodeURIComponent(this.voiceId)}` +
      '?output_format=mp3_44100_128';
    const res = await fetch(url, {
      method: 'POST',
      headers: { 'xi-api-key': this.apiKey, 'Content-Type': 'application/json', Accept: 'audio/mpeg' },
      body: JSON.stringify({ text, model_id: TTS_MODEL })
    });
    if (!res.ok) throw ttsError(res.status, await res.text(), this.apiKey);
    const audio = Buffer.from(await res.arrayBuffer());
    if (audio.length === 0) throw ttsError(res.status, 'empty audio body', this.apiKey);
    fs.writeFileSync(file, audio);
    const info = execFileSync('afinfo', [file]).toString();
    const dur = Number(/estimated duration: ([\d.]+)/.exec(info)?.[1]);
    if (!(dur > 0)) throw new Error(`could not read the duration of ${file}`);
    return { file, dur };
  }

  /** A caption bar pinned to the foot of the page, spoken aloud. */
  async caption(page: Page, step: string, text: string) {
    // Fetch the voice first, so the network wait doesn't leave the caption up before it.
    let spoken = text.replace(/[“”]/g, '');
    if (this.strip) spoken = spoken.split(` ${this.strip}`).join('');
    const clip = await this.speak(spoken);
    await page.evaluate(
      ([s, t]) => {
        document.getElementById('demo-caption')?.remove();
        const bar = document.createElement('div');
        bar.id = 'demo-caption';
        bar.style.cssText =
          'position:fixed;left:50%;bottom:18px;transform:translateX(-50%);z-index:99999;max-width:900px;' +
          'background:rgba(24,22,20,.92);color:#fff;font:600 16px/1.4 system-ui,sans-serif;padding:12px 18px;' +
          'border-radius:10px;box-shadow:0 6px 24px rgba(0,0,0,.3);pointer-events:none';
        // On a phone-width page the bar would shrink to half the screen.
        if (window.innerWidth < 600) bar.style.width = 'calc(100vw - 24px)';
        bar.innerHTML = `<span style="color:#f0b45a;margin-right:8px">${s}</span>${t}`;
        document.body.appendChild(bar);
      },
      [step, text]
    );
    this.cues.push({ at: (Date.now() - this.t0) / 1000, ...clip, text: spoken });
    await pause(page, Math.round(clip.dur * 1000) + 700);
  }

  /** Outlines every match for a moment, to point at what the caption names. */
  async highlight(page: Page, selector: string) {
    await page.locator(selector).evaluateAll((els) => {
      for (const el of els as HTMLElement[]) {
        el.style.outline = '3px solid #f0b45a';
        el.style.outlineOffset = '3px';
        el.style.borderRadius = '6px';
      }
    });
  }

  /** Writes cues.json; call as the last line of the test body. */
  save() {
    fs.mkdirSync(this.dir, { recursive: true });
    const file = path.join(this.dir, 'cues.json');
    fs.writeFileSync(file, JSON.stringify({ bodyMs: Date.now() - this.t0, cues: this.cues }, null, 2));
    return file;
  }
}
