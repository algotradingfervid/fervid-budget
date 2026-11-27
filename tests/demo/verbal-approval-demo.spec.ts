import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import { test, expect, admin, createUser, login, today } from '../e2e/fixtures';

/**
 * A narrated screen recording of CR-01 · Paid on verbal approval, for showing
 * the client. One browser window, one video: the employee, Accounts and the
 * approver sign in one after another. Run with
 *   npx playwright test -c tests/demo/playwright.demo.config.ts
 * The video lands in output/playwright/demo/.
 */

const pause = (page: Page, ms = 1600) => page.waitForTimeout(ms);

// Narration: each caption is also spoken (macOS `say`), the page waits for the
// sentence to finish, and the clip's start time is logged so a later ffmpeg
// step can lay the voice track under the video.
const VOICE_DIR = path.resolve('output/playwright/demo/narration');
const t0 = { at: 0 };
const runId = Date.now().toString(36).slice(-4);
const cues: { at: number; file: string; dur: number }[] = [];
function speak(text: string): { file: string; dur: number } {
  fs.mkdirSync(VOICE_DIR, { recursive: true });
  const file = path.join(VOICE_DIR, `cue-${String(cues.length).padStart(2, '0')}.aiff`);
  execFileSync('say', ['-v', process.env.DEMO_VOICE ?? 'Aman', '-r', '172', '-o', file, text]);
  const info = execFileSync('afinfo', [file]).toString();
  const dur = Number(/estimated duration: ([\d.]+)/.exec(info)?.[1] ?? '3');
  return { file, dur };
}

/** A caption bar pinned to the top of the page, so the video explains itself. */
async function caption(page: Page, step: string, text: string) {
  await page.evaluate(
    ([s, t]) => {
      document.getElementById('demo-caption')?.remove();
      const bar = document.createElement('div');
      bar.id = 'demo-caption';
      bar.style.cssText =
        'position:fixed;left:50%;bottom:18px;transform:translateX(-50%);z-index:99999;max-width:900px;' +
        'background:rgba(24,22,20,.92);color:#fff;font:600 16px/1.4 system-ui,sans-serif;padding:12px 18px;' +
        'border-radius:10px;box-shadow:0 6px 24px rgba(0,0,0,.3);pointer-events:none';
      bar.innerHTML = `<span style="color:#f0b45a;margin-right:8px">${s}</span>${t}`;
      document.body.appendChild(bar);
    },
    [step, text]
  );
  const clip = speak(text.replace(/[“”]/g, '').split(` ${runId}`).join(''));
  cues.push({ at: (Date.now() - t0.at) / 1000, ...clip });
  await pause(page, Math.round(clip.dur * 1000) + 700);
}

async function signOut(page: Page) {
  await page.context().clearCookies();
}

async function scrollTo(page: Page, selector: string) {
  await page.locator(selector).first().scrollIntoViewIfNeeded();
  await pause(page, 900);
}

test('CR-01 · paid on verbal approval, end to end', async ({ page, browser }) => {
  test.setTimeout(420_000);
  t0.at = Date.now();
  // People for the story, made by the admin in an unrecorded window.
  const adminContext = await browser.newContext();
  const adminPage = await adminContext.newPage();
  await login(adminPage, admin.email, admin.password);
  const arun = await createUser(adminPage, 'Arun', runId, [/^Requester/]);
  const kavita = await createUser(adminPage, 'Kavita', runId, [/^Manager/]);
  const priya = await createUser(adminPage, 'Priya', runId, [/^Accounts/]);
  await adminContext.close();

  // 1 · Employee raises a normal request.
  await login(page, arun.email, arun.password);
  await caption(page, 'CR-01', 'Paid on verbal approval. When the approver is away, the requester records their phone approval, Accounts pays, and the approver records it later.');
  await caption(page, '1 / 7', `Employee ${arun.name} raises an ordinary (not urgent) request, approver ${kavita.name}.`);
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill('Generator alternator repair, site office');
  await page.locator('#project').selectOption({ label: 'Operations' });
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill('185000');
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill('Generator down at the site office; alternator needs replacing.');
  await page.getByLabel('Approver').selectOption({ label: kavita.name });
  await pause(page);
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(page.url()).pathname.split('/')[2]);
  await page.goto(`/requests/${id}`);
  await caption(page, '1 / 7', 'The request is Awaiting approval. Accounts cannot pay it yet.');

  // 2 · Approver is away: employee marks urgent with the verbal approval.
  await caption(page, '2 / 7', `${kavita.name} is away. ${arun.name} phones her, she says yes. He presses “Mark as urgent”.`);
  await page.getByRole('link', { name: 'Mark as urgent' }).click();
  const sheet = page.locator('#mark-urgent-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByLabel(/Why is it urgent/).pressSequentially('Generator down, site stopped', { delay: 40 });
  await sheet.getByRole('checkbox', { name: /is unavailable and approved this verbally/ }).check();
  await sheet.getByLabel('How').selectOption('phone');
  await sheet.getByLabel(/^Note/).pressSequentially('Away at Pune audit till Friday; approved on call 10:40', { delay: 25 });
  await caption(page, '2 / 7', 'He records how and when the verbal approval was given, with a note.');
  await sheet.getByRole('button', { name: 'Mark as urgent' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
  await caption(page, '2 / 7', 'Now Urgent. The approver and Accounts get the URGENT notice straight away.');
  await scrollTo(page, 'ol.thread');
  await caption(page, '2 / 7', 'History: “marked urgent (was normal)” with the verbal approval details.');
  await signOut(page);

  // 3 · Accounts finds it and pays on verbal approval.
  await login(page, priya.email, priya.password);
  await page.goto('/notifications');
  await caption(page, '3 / 7', `Accounts (${priya.name}) is notified that it can be paid on a verbal approval.`);
  await page.goto('/accounts-queue');
  await page.getByRole('link', { name: /Urgent · verbal approval/ }).click();
  await caption(page, '3 / 7', 'New Accounts queue tab: “Urgent · verbal approval”, showing who recorded it.');
  const card = page.locator('.req-card').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await card.getByRole('link', { name: 'Pay on verbal approval' }).click();
  const confirm = page.locator('#pay-verbal-sheet');
  await caption(page, '3 / 7', 'Accounts must confirm they have checked the verbal approval before paying.');
  await confirm.getByRole('checkbox', { name: /I've checked this verbal approval/ }).check();
  await pause(page, 900);
  await confirm.getByRole('button', { name: 'Pay on verbal approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
  await caption(page, '4 / 7', 'Payment entry warns the approval is not yet in the app. Paid today: no “cannot precede approval” error.');
  await page.getByLabel('Amount actually paid').fill('185000');
  await page.getByLabel('Paid on').fill(today());
  await page.getByLabel('Payment mode').selectOption('neft');
  await page.getByLabel('Transaction / UTR reference').pressSequentially('N22126111800931', { delay: 30 });
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const settle = page.locator('.overlay .sheet');
  await expect(settle).toBeVisible();
  await settle.locator('input[name="settlement"][value="settled"]').check();
  await pause(page, 900);
  await settle.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
  const paymentPath = new URL(page.url()).pathname;
  await page.goto(`/requests/${id}`);
  await caption(page, '4 / 7', 'The request shows “Paid · approval to be recorded” and “Paid on verbal approval”.');
  await signOut(page);

  // 5 · The approver records the approval.
  await login(page, kavita.email, kavita.password);
  await page.goto('/approvals');
  await caption(page, '5 / 7', `${kavita.name} is back. Approvals: “Paid on your verbal approval. Record your approval.”`);
  const approvalCard = page.locator('.req-card').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
  await approvalCard.getByRole('link', { name: 'Record approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
  await caption(page, '5 / 7', 'The request page explains who recorded the verbal approval and who paid.');
  await page.locator('.action-bar').getByRole('button', { name: 'Record approval' }).click();
  const record = page.locator('#record-approval-sheet');
  await expect(record).toBeVisible();
  await caption(page, '5 / 7', 'One button, no amount to type.');
  await record.getByRole('button', { name: 'Record approval' }).click();
  await expect(page).toHaveURL(new RegExp(`/requests/${id}$`));
  await caption(page, '6 / 7', 'Completed. The pill “Paid on verbal approval” stays on the record permanently.');
  await scrollTo(page, 'ol.thread');
  await caption(page, '6 / 7', 'History: raised → marked urgent with verbal approval → paid → approval recorded, with the gap.');
  await signOut(page);

  // 7 · Ledger and payment detail.
  await login(page, priya.email, priya.password);
  await page.goto('/payments?show=verbal');
  await caption(page, '7 / 7', 'Payments ledger filter: “Paid on verbal approval” lists every such payment.');
  await page.goto(paymentPath);
  await caption(page, '7 / 7', 'Payment detail: verbal approver, how, who recorded and checked it, and when the approval was recorded.');
  await pause(page, 1500);
  fs.writeFileSync(path.join(VOICE_DIR, 'cues.json'), JSON.stringify({ bodyMs: Date.now() - t0.at, cues }, null, 2));
});
