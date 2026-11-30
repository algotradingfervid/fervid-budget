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

/**
 * Opens the setup tab with its checklist unfolded (#checklist; a reload keeps
 * it) and returns the checklist's storage key for this user.
 */
async function openTutorials(page: Page, hash = '#checklist') {
  await page.goto(`/help/tutorials?series=setup${hash}`);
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
    await adminPage.locator('.tut-checklist summary').click();
    // Ticking still counts, and a later well-formed hash still opens a video.
    const before = await adminPage.locator('.tut-checklist input:checked').count();
    await box(adminPage, '01-1').setChecked(!(await box(adminPage, '01-1').isChecked()));
    const after = await adminPage.locator('.tut-checklist input:checked').count();
    expect(after).not.toBe(before);
    await expect(progress(adminPage)).toHaveText(`${after} of ${STEPS} steps done.`);
    await adminPage.goto('/help/tutorials?v=02');
    await expect(adminPage.locator('a.tut-row[data-id="02"]')).toHaveAttribute('aria-current', 'true');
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
  test('series are tabs, Day to day first; previous and next stay within a series', async ({ adminPage }) => {
    await adminPage.goto('/help/tutorials');
    await expect(adminPage.locator('h1')).toHaveText('Help videos');
    const tabs = adminPage.getByRole('navigation', { name: 'Video series' }).getByRole('link');
    await expect(tabs).toHaveText([/^Day to day\s+2$/, /^Setup\s+2$/]);
    await expect(tabs.first()).toHaveAttribute('aria-current', 'page');
    // Only the selected series is listed, with no player and no checklist.
    await expect(adminPage.locator('a.tut-row')).toHaveCount(2);
    await expect(adminPage.locator('a.tut-row[data-id="01"]')).toHaveCount(0);
    await expect(adminPage.locator('video')).toHaveCount(0);
    await expect(adminPage.locator('#checklist')).toHaveCount(0);

    // The last using video has no "Next" into the setup series.
    await adminPage.locator('a.tut-row[data-id="22"]').click();
    await expect(adminPage).toHaveURL(/[?&]v=22\b/);
    const pay = adminPage.locator('section.tut-player');
    await expect(pay.locator('h2')).toHaveText('Pay a request');
    await expect(pay.locator('.tut-nav a')).toHaveCount(1);
    await expect(pay.locator('.tut-nav a')).toHaveText(/^← Previous\s*1\. Approve a request$/);
    // The first setup video has no "Previous" back into the using series.
    await tabs.nth(1).click();
    await expect(tabs.nth(1)).toHaveAttribute('aria-current', 'page');
    await adminPage.locator('a.tut-row[data-id="01"]').click();
    const welcome = adminPage.locator('section.tut-player');
    await expect(welcome.locator('h2')).toHaveText('Welcome and first sign-in');
    await expect(welcome.locator('.tut-nav a')).toHaveCount(1);
    await expect(welcome.locator('.tut-nav a')).toHaveText(/^Next →\s*2\. Company rules$/);
  });

  test('the setup checklist is folded, its count in the summary', async ({ adminPage }) => {
    await adminPage.goto('/help/tutorials?series=setup');
    const checklist = adminPage.locator('details#checklist');
    await expect(checklist).not.toHaveAttribute('open');
    await expect(box(adminPage, '01-1')).toBeHidden();
    await expect(checklist.locator('summary')).toHaveText(new RegExp(`Your setup checklist\\s+\\d+ of ${STEPS} steps done\\.`));
    await checklist.locator('summary').click();
    await expect(box(adminPage, '01-1')).toBeVisible();
    // The intro's link unfolds it too.
    await adminPage.goto('/help/tutorials?series=setup');
    await adminPage.getByRole('link', { name: 'setup checklist' }).click();
    await expect(box(adminPage, '01-1')).toBeVisible();
  });
});

test.describe('help videos without JavaScript', () => {
  test.use({ javaScriptEnabled: false });

  test('filter, player and back link are plain links that keep the tab and filter', async ({ adminPage }) => {
    await adminPage.goto('/help/tutorials');
    const chips = adminPage.getByRole('navigation', { name: 'Who is it for' }).getByRole('link');
    await expect(chips).toHaveText([/^All\s+2$/, /^Requesters\s+1$/, /^Approvers\s+1$/, /^Accounts\s+0$/, /^Finance & admins\s+0$/]);
    // tutorialAudience: 21 is for requesters, 22 for approvers.
    await chips.filter({ hasText: 'Requesters' }).click();
    await expect(adminPage).toHaveURL(/for=requesters/);
    await expect(chips.filter({ hasText: 'Requesters' })).toHaveAttribute('aria-current', 'page');
    await expect(adminPage.locator('a.tut-row')).toHaveText([/Approve a request/]);

    // The player opens as its own view, the list beside it.
    await adminPage.locator('a.tut-row[data-id="21"]').click();
    await expect(adminPage.locator('section.tut-player h2')).toHaveText('Approve a request');
    await expect(adminPage.locator('section.tut-player video')).toHaveCount(1);
    await expect(adminPage.locator('.tut-side a.tut-row[data-id="21"]')).toHaveAttribute('aria-current', 'true');
    // Back returns to the same tab and filter.
    await adminPage.getByRole('link', { name: '← All Day to day videos' }).click();
    await expect(adminPage).toHaveURL(/for=requesters/);
    await expect(adminPage).toHaveURL(/series=using/);
    await expect(adminPage.locator('section.tut-player')).toHaveCount(0);
    await expect(adminPage.locator('a.tut-row')).toHaveCount(1);

    // The title search is a plain form too.
    await adminPage.goto('/help/tutorials');
    await adminPage.getByLabel('Search video titles').fill('pay');
    await adminPage.getByRole('button', { name: 'Search' }).click();
    await expect(adminPage.locator('a.tut-row')).toHaveText([/Pay a request/]);
    // No sideways scroll.
    expect(await adminPage.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  });
});
