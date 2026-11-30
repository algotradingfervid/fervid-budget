import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { type Browser, type Page } from '@playwright/test';
import * as story from './story';
import { postForm, signIn } from './state';
import { offCamera } from './tutorial';

/**
 * Video 35 — Forgot your password. Values for this video only; the story
 * company is story.ts. Built on top of companyAfter(page, 8).
 *
 * The company starts with email OFF (no mail server saved), the way DOSA is
 * run while it works alongside email approvals. Later in the video email is
 * switched on again, off camera, with video 7's settings, to show the emailed
 * reset link.
 */

/** A wrong password Vikram types first (it is his starting password with last year in it). */
export const wrongPassword = 'Sunrise@Team2025';
/** The temporary password Priya gives Vikram (email off). */
export const tempPassword = 'Pune#Metro4Vikram';
/** The password Kavya chooses from her emailed reset link (email on). */
export const kavyaNewPassword = 'Kavya#Office2026';

const REPO = path.resolve(__dirname, '../..');

/** Saves the Notification rules mail settings as Priya: video 7's values, or with no mail server (email off). */
async function saveMail(page: Page, on: boolean) {
  const n = story.notifications;
  await page.goto('/admin/notifications');
  await postForm(page, '/admin/notifications/smtp', [
    ['smtp_host', on ? n.smtpHost : ''], ['smtp_port', String(n.smtpPort)], ['smtp_username', n.smtpUsername],
    ['smtp_from_name', n.fromName], ['smtp_from_addr', n.fromAddress], ['base_url', n.baseUrl], ['management_recipients', n.managementCopy]
  ]);
}

/** Off camera, before recording: email off. The page is left signed in as Priya. */
export async function afterState35(page: Page) {
  await saveMail(page, false);
}

/** Off camera, mid-recording (under a transition card): Priya switches email back on. */
export async function emailOn(browser: Browser, baseURL: string) {
  await offCamera(browser, baseURL, async (p) => {
    await signIn(p, story.admin.email, story.admin.password);
    await saveMail(p, true);
  });
}

/**
 * The link in the newest reset email queued for `email`, as it would arrive in
 * the person's inbox. The recording server sends no mail, so it is read from
 * this port's outbox; only the path and token are kept, so the page opens on
 * the recording server.
 */
export function resetLinkFor(port: string, email: string) {
  const db = path.join(REPO, 'output/tutorials/runtime', port, 'fervid.db');
  const body = execFileSync('sqlite3', [db, `SELECT body FROM mail_outbox WHERE event='password_reset' AND to_list LIKE '%${email.replace(/'/g, '')}%' ORDER BY id DESC LIMIT 1`], { encoding: 'utf8' });
  const m = /\/login\/reset\?token=[0-9a-f]{64}/.exec(body);
  if (!m) throw new Error(`no reset link queued for ${email}`);
  return m[0];
}
