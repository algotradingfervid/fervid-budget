import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

/**
 * The narration voice (README.md, "Voice"): one ElevenLabs request per
 * sentence, with the neighbouring sentences sent as previous_text/next_text so
 * the intonation runs on across clips; every clip trimmed to the same small
 * margin of silence, so the pauses between sentences are the ones the
 * tutorial engine inserts, never the model's. Clips are cached on disk, keyed
 * by everything that changes the audio, so a re-recording spends no
 * characters.
 */

export const REPO = path.resolve(__dirname, '../..');
const ENV_FILE = path.join(REPO, '.env');
if (fs.existsSync(ENV_FILE)) process.loadEnvFile(ENV_FILE);

const FFMPEG = fs.existsSync('/opt/homebrew/bin/ffmpeg') ? '/opt/homebrew/bin/ffmpeg' : 'ffmpeg';
const FFPROBE = fs.existsSync('/opt/homebrew/bin/ffprobe') ? '/opt/homebrew/bin/ffprobe' : 'ffprobe';

export const CACHE_DIR = path.join(REPO, 'output/tutorials/tts-cache');
const USAGE_LOG = path.join(REPO, 'output/tutorials/tts-usage.jsonl');

/** Chosen settings and the reasons for them are in README.md. */
export const VOICE = {
  model: 'eleven_multilingual_v2',
  outputFormat: 'mp3_44100_128',
  seed: 20261130,
  settings: { stability: 0.55, similarity_boost: 0.78, style: 0.12, use_speaker_boost: true, speed: 0.93 }
};

/** Silence left on each side of a trimmed clip, seconds. */
export const CLIP_MARGIN = 0.06;

// ---------------------------------------------------------------- pronunciation

const ONES = ['zero', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine', 'ten', 'eleven', 'twelve',
  'thirteen', 'fourteen', 'fifteen', 'sixteen', 'seventeen', 'eighteen', 'nineteen'];
const TENS = ['', '', 'twenty', 'thirty', 'forty', 'fifty', 'sixty', 'seventy', 'eighty', 'ninety'];

function below100(n: number): string {
  if (n < 20) return ONES[n];
  return TENS[Math.floor(n / 10)] + (n % 10 ? '-' + ONES[n % 10] : '');
}

function below1000(n: number): string {
  const h = Math.floor(n / 100);
  const r = n % 100;
  return [h ? `${ONES[h]} hundred` : '', r ? below100(r) : ''].filter(Boolean).join(' ');
}

/** A whole number in words, the Indian way: crore, lakh, thousand. */
export function indianWords(n: number): string {
  if (!Number.isInteger(n) || n < 0) throw new Error(`indianWords: ${n} is not a whole number`);
  if (n === 0) return 'zero';
  const parts: string[] = [];
  const crore = Math.floor(n / 10000000);
  const lakh = Math.floor((n % 10000000) / 100000);
  const thousand = Math.floor((n % 100000) / 1000);
  const rest = n % 1000;
  if (crore) parts.push(`${indianWords(crore)} crore`);
  if (lakh) parts.push(`${below100(lakh)} lakh`);
  if (thousand) parts.push(`${below100(thousand)} thousand`);
  if (rest) parts.push(below1000(rest));
  return parts.join(' ');
}

/** A year like 2026 as people say it: "twenty twenty-six". */
function yearWords(y: number): string {
  return `${below100(Math.floor(y / 100))} ${y % 100 < 10 ? 'oh ' + ONES[y % 100] : below100(y % 100)}`;
}

/** Whole-word replacements, applied to the spoken text only. */
const WORDS: [RegExp, string][] = [
  [/\be\.g\.,?/gi, 'for example,'],
  [/\bi\.e\.,?/gi, 'that is,'],
  [/\betc\./gi, 'and so on'],
  [/\bTDS\b/g, 'T. D. S.'],
  [/\bTCS\b/g, 'T. C. S.'],
  [/\bGSTIN\b/g, 'G. S. T. I. N.'],
  [/\bGST\b/g, 'G. S. T.'],
  [/\bPAN\b/g, 'pan'],
  [/\bIFSC\b/g, 'I. F. S. C.'],
  [/\bNEFT\b/g, 'neft'],
  [/\bRTGS\b/g, 'R. T. G. S.'],
  [/\bUPI\b/g, 'U. P. I.'],
  [/\bEMD\b/g, 'E. M. D.'],
  [/\bPBG\b/g, 'P. B. G.'],
  [/\bICD\b/g, 'I. C. D.'],
  [/\bMSME\b/g, 'M. S. M. E.'],
  [/\bEPF\b/g, 'E. P. F.'],
  [/\bESI\b/g, 'E. S. I.'],
  [/\bPDF\b/g, 'P. D. F.'],
  [/\bCSV\b/g, 'C. S. V.'],
  [/\bSMTP\b/g, 'S. M. T. P.'],
  [/\bURL\b/g, 'U. R. L.'],
  [/\b194([CJQ])\b/g, 'one ninety-four $1'],
  [/\bPvt Ltd\b/g, 'Private Limited'],
  [/\bFY\b/g, 'financial year'],
  [/\bSIP\b/g, 'S. I. P.'],
  [/\bDOSA\b/g, 'dosa'], // the product: said as the word (like the food), not spelt out
  [/\b00001\b/g, 'zero zero zero zero one'],
  [/ & /g, ' and '],
  [/\+ New request/g, 'New request'],
  [/[“”"]/g, ''],
  [/ — /g, ', '],
  [/→/g, 'to']
];

/**
 * The words the narrator says for a written caption: ₹ amounts in rupees and
 * lakh, request numbers in plain words, letters spelt out. The caption keeps
 * the written form.
 */
export function spoken(text: string): string {
  let s = text;
  // PR-2026-000001 → "P R twenty twenty-six, number one"
  s = s.replace(/\b([A-Z]{2,4})-(\d{4})-0*(\d+)\b/g, (_m, p: string, y: string, n: string) =>
    `${p.split('').join(' ')} ${yearWords(Number(y))}, number ${indianWords(Number(n))}`);
  // FY 2026–27 → financial year twenty twenty-six to twenty-seven
  s = s.replace(/\b(\d{4})[–-](\d{2})\b/g, (_m, a: string, b: string) => `${yearWords(Number(a))} to ${below100(Number(b))}`);
  // ₹1,85,000 / ₹2.5 lakh / ₹50,000.00
  s = s.replace(/₹\s?([\d,]+)(?:\.(\d{1,2}))?(\s?(?:lakh|crore))?/g, (_m, whole: string, paise: string | undefined, unit: string | undefined) => {
    const n = Number(whole.replace(/,/g, ''));
    if (unit) return `${indianWords(n)}${unit} rupees`;
    const p = paise ? Number(paise.padEnd(2, '0')) : 0;
    return `${indianWords(n)} rupees${p ? ` and ${below100(p)} paise` : ''}`;
  });
  for (const [re, to] of WORDS) s = s.replace(re, to);
  return s.replace(/\s{2,}/g, ' ').trim();
}

// ---------------------------------------------------------------- synthesis

export type Clip = { text: string; spoken: string; wav: string; dur: number; cached: boolean };

function requireEnv(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`${name} is not set: add it to ${ENV_FILE} or the environment.`);
  return value;
}

function ttsError(status: number, body: string, key: string): Error {
  let message = body.slice(0, 500);
  try {
    const detail = JSON.parse(body)?.detail;
    if (typeof detail?.message === 'string') message = detail.message;
    else if (Array.isArray(detail)) message = detail.map((d) => d?.msg).join('; ');
    else if (typeof detail === 'string') message = detail;
  } catch {
    // not JSON: keep the raw text
  }
  return new Error(`ElevenLabs text-to-speech failed: HTTP ${status}: ${message.split(key).join('[key]')}`);
}

function wavDuration(file: string): number {
  const out = execFileSync(FFPROBE, ['-v', 'error', '-show_entries', 'format=duration', '-of', 'default=nw=1:nk=1', file]).toString();
  const d = Number(out.trim());
  if (!(d > 0)) throw new Error(`could not read the duration of ${file}`);
  return d;
}

/**
 * Trims leading and trailing silence (below -45 dBFS) and leaves exactly
 * CLIP_MARGIN of digital silence on each side: 44.1 kHz mono 16-bit WAV.
 */
function trimClip(mp3: string, wav: string) {
  const ms = Math.round(CLIP_MARGIN * 1000);
  // The tail pass needs 80 ms of sound before it stops trimming, so a click or
  // breath the model leaves after its own trailing pause is cut with it.
  const head = 'silenceremove=start_periods=1:start_threshold=-45dB:start_duration=0.02:detection=rms';
  const tail = 'silenceremove=start_periods=1:start_threshold=-45dB:start_duration=0.08:detection=rms';
  execFileSync(FFMPEG, ['-y', '-hide_banner', '-loglevel', 'error', '-i', mp3, '-af',
    `${head},areverse,${tail},areverse,adelay=${ms}:all=1,apad=pad_dur=${CLIP_MARGIN}`,
    '-ac', '1', '-ar', '44100', '-c:a', 'pcm_s16le', wav]);
}

async function requestTTS(text: string, previous: string, next: string, file: string): Promise<number> {
  const apiKey = requireEnv('ELEVENLABS_API_KEY');
  const voiceId = requireEnv('ELEVENLABS_VOICE_ID');
  const url = `https://api.elevenlabs.io/v1/text-to-speech/${encodeURIComponent(voiceId)}?output_format=${VOICE.outputFormat}`;
  const body: Record<string, unknown> = { text, model_id: VOICE.model, voice_settings: VOICE.settings, seed: VOICE.seed };
  if (previous) body.previous_text = previous;
  if (next) body.next_text = next;
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(url, {
      method: 'POST',
      headers: { 'xi-api-key': apiKey, 'Content-Type': 'application/json', Accept: 'audio/mpeg' },
      body: JSON.stringify(body)
    });
    if (res.ok) {
      const audio = Buffer.from(await res.arrayBuffer());
      if (audio.length === 0) throw ttsError(res.status, 'empty audio body', apiKey);
      fs.writeFileSync(file, audio);
      return text.length;
    }
    const detail = await res.text();
    // 429 = too many requests at once on this plan: wait and try again.
    if (res.status === 429 && attempt < 6) {
      await new Promise((r) => setTimeout(r, 1500 * attempt));
      continue;
    }
    throw ttsError(res.status, detail, apiKey);
  }
}

/**
 * Synthesises every line, in speaking order, so each request can carry its
 * neighbours. Returns the trimmed clips. `label` goes into the usage log.
 */
export async function synthesizeAll(lines: string[], label: string): Promise<Clip[]> {
  fs.mkdirSync(CACHE_DIR, { recursive: true });
  const said = lines.map(spoken);
  const clips: Clip[] = new Array(lines.length);
  let spent = 0;
  const jobs = lines.map((text, i) => async () => {
    const previous = said[i - 1] ?? '';
    const next = said[i + 1] ?? '';
    const key = createHash('sha256')
      .update(JSON.stringify({ text: said[i], previous, next, model: VOICE.model, voice: requireEnv('ELEVENLABS_VOICE_ID'), settings: VOICE.settings, seed: VOICE.seed, format: VOICE.outputFormat }))
      .digest('hex')
      .slice(0, 24);
    const mp3 = path.join(CACHE_DIR, `${key}.mp3`);
    const wav = path.join(CACHE_DIR, `${key}.wav`);
    let cached = fs.existsSync(mp3);
    if (!cached) {
      const chars = await requestTTS(said[i], previous, next, mp3 + '.part');
      fs.renameSync(mp3 + '.part', mp3);
      spent += chars;
      fs.appendFileSync(USAGE_LOG, JSON.stringify({ at: new Date().toISOString(), label, key, chars }) + '\n');
    }
    if (!fs.existsSync(wav)) trimClip(mp3, wav);
    clips[i] = { text, spoken: said[i], wav, dur: wavDuration(wav), cached };
  });
  // Two at a time: quick, and inside every plan's concurrency limit.
  const queue = [...jobs];
  await Promise.all([0, 1].map(async () => {
    while (queue.length) await queue.shift()!();
  }));
  const fresh = clips.filter((c) => !c.cached).length;
  console.log(`[voice] ${label}: ${lines.length} lines, ${fresh} synthesised (${spent} characters), ${lines.length - fresh} from cache`);
  return clips;
}
