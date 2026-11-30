import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Page } from '@playwright/test';
import { admin, createDataEntryUser, expect, login, test } from './fixtures';

/**
 * The Help videos page's script (web/static/tutorials.js): the reviewer's
 * MINORs 2-5. The server reads its tutorials folder on every page load, and
 * playwright.config.ts points it at an empty folder beside the database, so
 * these specs write four small videos there, two in each series, and remove
 * them afterwards.
 * The .mp4 files are stand-ins: nothing here plays a video.
 */

const folder = () => {
  const db = process.env.FERVID_E2E_DB;
  if (!db) throw new Error('FERVID_E2E_DB is not set: run the spec through playwright.config.ts');
  return join(dirname(db), 'tutorials');
};
const stems = ['01-welcome', '02-company-rules', '21-approve', '22-pay'];

test.beforeAll(() => {
  const dir = folder();
  mkdirSync(dir, { recursive: true });
  const details: Record<string, object> = {
    '01-welcome': { title: 'Welcome and first sign-in', duration: 336, chapters: [{ title: 'Introduction', start: 0 }] },
    '02-company-rules': { title: 'Company rules', duration: 342 },
    '21-approve': { title: 'Approve a request', duration: 120 },
    '22-pay': { title: 'Pay a request', series: 'using', duration: 150 }
  };
  for (const stem of stems) {
    writeFileSync(join(dir, `${stem}.json`), JSON.stringify(details[stem]));
    writeFileSync(join(dir, `${stem}.mp4`), 'not a real video');
  }
});

test.afterAll(() => {
  for (const stem of stems) {
    rmSync(join(folder(), `${stem}.json`), { force: true });
    rmSync(join(folder(), `${stem}.mp4`), { force: true });
  }
});

// Videos 1 and 2 have 2 and 3 checklist steps (tutorialChecklist).
const STEPS = 5;

/** Opens the page and returns the checklist's storage key for this user. */
async function openTutorials(page: Page, hash = '') {
  await page.goto(`/help/tutorials${hash}`);
  const user = await page.locator('#tutorials').getAttribute('data-user');
  expect(user, 'the page names the signed-in user').toMatch(/^[1-9]\d*$/);
  return `fervid-tutorials-checklist-v1-user-${user}`;
}

const box = (page: Page, key: string) => page.locator(`.tut-checklist input[data-key="${key}"]`);
const progress = (page: Page) => page.locator('#tut-progress');

test.describe('setup videos checklist', () => {
  test('a malformed address hash does not stop the checklist (MINOR 2)', async ({ adminPage }) => {
    const errors: string[] = [];
    adminPage.on('pageerror', error => errors.push(error.message));
    await openTutorials(adminPage, '#%E0');
    await expect(progress(adminPage)).toHaveText(/^\d+ of 5 steps done\.$/);
    // Ticking still counts, and a later well-formed hash still opens a video.
    const before = await adminPage.locator('.tut-checklist input:checked').count();
    await box(adminPage, '01-1').setChecked(!(await box(adminPage, '01-1').isChecked()));
    const after = await adminPage.locator('.tut-checklist input:checked').count();
    expect(after).not.toBe(before);
    await expect(progress(adminPage)).toHaveText(`${after} of ${STEPS} steps done.`);
    await adminPage.goto('/help/tutorials#02');
    await expect(adminPage.locator('a.tut-card[data-id="02"]')).toHaveAttribute('aria-current', 'true');
    expect(errors, 'no script error on the page').toEqual([]);
  });

  test('a saved checklist that is not a plain object starts afresh (MINOR 3)', async ({ adminPage }) => {
    const key = await openTutorials(adminPage);
    for (const saved of ['"text"', '5', 'true', '[1,2]', 'null']) {
      await adminPage.evaluate(([k, v]) => localStorage.setItem(k, v), [key, saved]);
      await adminPage.reload();
      await expect(progress(adminPage), `saved ${saved}`).toHaveText(`0 of ${STEPS} steps done.`);
      await box(adminPage, '01-1').check();
      await expect(progress(adminPage), `saved ${saved}`).toHaveText(`1 of ${STEPS} steps done.`);
      expect(JSON.parse((await adminPage.evaluate(k => localStorage.getItem(k), key)) ?? ''), `saved ${saved}`).toEqual({ '01-1': true });
      await adminPage.reload();
      await expect(box(adminPage, '01-1'), `saved ${saved}: the tick is kept`).toBeChecked();
    }
    await adminPage.evaluate(k => localStorage.removeItem(k), key);
  });

  test('each user has their own ticks in a shared browser (MINOR 4)', async ({ adminPage, runId }) => {
    const other = await createDataEntryUser(adminPage, `tut-${runId}`);
    const adminKey = await openTutorials(adminPage);
    await adminPage.evaluate(k => localStorage.removeItem(k), adminKey);
    await adminPage.reload();
    await expect(adminPage.locator('.tut-checklist')).toContainText('Your ticks are kept in this browser');
    await box(adminPage, '01-1').check();

    // Another person signs in on the same browser: none of the admin's ticks.
    await adminPage.context().clearCookies();
    await login(adminPage, other.email, other.password);
    const otherKey = await openTutorials(adminPage);
    expect(otherKey).not.toBe(adminKey);
    await expect(box(adminPage, '01-1')).not.toBeChecked();
    await expect(progress(adminPage)).toHaveText(`0 of ${STEPS} steps done.`);
    await box(adminPage, '02-1').check();

    // The admin comes back to their own ticks, without the other person's.
    await adminPage.context().clearCookies();
    await login(adminPage, admin.email, admin.password);
    await openTutorials(adminPage);
    await expect(box(adminPage, '01-1')).toBeChecked();
    await expect(box(adminPage, '02-1')).not.toBeChecked();
    await adminPage.evaluate(keys => keys.forEach(k => localStorage.removeItem(k)), [adminKey, otherKey]);
  });

  test('ticks saved under the old shared key carry over once to the first user (MINOR 4)', async ({ adminPage, runId }) => {
    const OLD = 'fervid-tutorials-checklist-v1';
    const other = await createDataEntryUser(adminPage, `tutold-${runId}`);
    const adminKey = await openTutorials(adminPage);
    await adminPage.evaluate(([oldKey, k]) => {
      localStorage.removeItem(k);
      localStorage.setItem(oldKey, JSON.stringify({ '01-2': true, '02-3': true }));
    }, [OLD, adminKey]);
    await adminPage.reload();
    await expect(box(adminPage, '01-2')).toBeChecked();
    await expect(box(adminPage, '02-3')).toBeChecked();
    await expect(progress(adminPage)).toHaveText(`2 of ${STEPS} steps done.`);
    const stored = await adminPage.evaluate(([oldKey, k]) => [localStorage.getItem(oldKey), localStorage.getItem(k)], [OLD, adminKey]);
    expect(stored[0], 'the old shared key is removed').toBeNull();
    expect(JSON.parse(stored[1] ?? 'null')).toEqual({ '01-2': true, '02-3': true });

    // Only once: the next person on this browser starts with no ticks.
    await adminPage.context().clearCookies();
    await login(adminPage, other.email, other.password);
    const otherKey = await openTutorials(adminPage);
    await expect(progress(adminPage)).toHaveText(`0 of ${STEPS} steps done.`);

    // A user who already has their own ticks keeps them; the old key stays
    // for whoever has none yet.
    await adminPage.evaluate(([oldKey, k]) => {
      localStorage.setItem(k, JSON.stringify({ '01-1': true }));
      localStorage.setItem(oldKey, JSON.stringify({ '02-1': true }));
    }, [OLD, otherKey]);
    await adminPage.reload();
    await expect(box(adminPage, '01-1')).toBeChecked();
    await expect(box(adminPage, '02-1')).not.toBeChecked();
    await adminPage.evaluate(keys => keys.forEach(k => localStorage.removeItem(k)), [OLD, adminKey, otherKey]);
  });

  test('"Clear all ticks" stays one button outside the live region (MINOR 5)', async ({ adminPage }) => {
    const key = await openTutorials(adminPage);
    await adminPage.evaluate(k => localStorage.removeItem(k), key);
    await adminPage.reload();
    const clear = adminPage.getByRole('button', { name: 'Clear all ticks' });
    await expect(clear).toBeHidden();

    await box(adminPage, '01-1').check();
    await expect(clear).toBeVisible();
    // The live region holds the progress text only.
    await expect(progress(adminPage)).toHaveText(`1 of ${STEPS} steps done.`);
    expect(await progress(adminPage).evaluate(el => el.children.length)).toBe(0);
    // Further changes keep the same button.
    await clear.evaluate(el => { (el as HTMLElement).dataset.marker = 'same'; });
    await box(adminPage, '01-2').check();
    await box(adminPage, '02-1').check();
    await expect(progress(adminPage)).toHaveText(`3 of ${STEPS} steps done.`);
    await expect(clear).toHaveAttribute('data-marker', 'same');

    // Used from the keyboard, focus stays in the checklist.
    await clear.focus();
    await adminPage.keyboard.press('Enter');
    await expect(progress(adminPage)).toHaveText(`0 of ${STEPS} steps done.`);
    await expect(clear).toBeHidden();
    expect(await adminPage.evaluate(() => document.activeElement?.closest('.tut-checklist') !== null &&
      document.activeElement !== document.body)).toBe(true);
    await expect(adminPage.locator('.tut-checklist input:checked')).toHaveCount(0);
  });
});

test.describe('help videos series', () => {
  test('the using series comes first, and previous and next stay within a series', async ({ adminPage }) => {
    await adminPage.goto('/help/tutorials');
    await expect(adminPage.locator('h1')).toHaveText('Help videos');
    await expect(adminPage.locator('.tut-series h2')).toHaveText(['Using DOSA day to day', 'Setting up DOSA for a new company']);
    await expect(adminPage.locator('#videos-using a.tut-card')).toHaveCount(2);
    await expect(adminPage.locator('#videos-setup a.tut-card')).toHaveCount(2);

    // The last using video has no "Next" into the setup series.
    await adminPage.locator('#videos-using a.tut-card[data-id="22"]').click();
    const pay = adminPage.locator('section.tut-player[id="22"]');
    await expect(pay).toBeVisible();
    await expect(pay.locator('.tut-nav a')).toHaveCount(1);
    await expect(pay.locator('.tut-nav a')).toHaveAttribute('href', '#21');
    // The first setup video has no "Previous" back into the using series.
    await adminPage.goto('/help/tutorials#01');
    const welcome = adminPage.locator('section.tut-player[id="01"]');
    await expect(welcome).toBeVisible();
    await expect(welcome.locator('.tut-nav a')).toHaveCount(1);
    await expect(welcome.locator('.tut-nav a')).toHaveAttribute('href', '#02');
    // The checklist counts only the setup videos' steps.
    await expect(progress(adminPage)).toHaveText(new RegExp(`^\\d+ of ${STEPS} steps done\\.$`));
  });
});
