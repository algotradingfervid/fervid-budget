import { test, expect } from './fixtures';

/*
 * The sign-in card's logo is drawn large enough to read the small word under
 * each tile (Documents, Orders, Spend, Approvals), and never wider than the
 * card. The logo is a CSS background, so its size is read from the computed
 * style and the SVG itself: in both the full logo and the 2x2 mark the small
 * words are outlined glyphs at scale(0.00273) of a font whose capitals are
 * 1490 units tall ("M654 0H150V1490", the D of Documents), inside an optional
 * outer scale(...) group, in a viewBox whose height maps to the rendered height.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'Each test sets its own viewport.');
});

const LOGOGRID_CAP_UNITS = 1490;
const LOGOGRID_MIN_CAP_PX = 7;

for (const width of [1440, 1024, 600, 390]) {
  test(`sign-in logo words are readable and the logo fits the card at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    for (const path of ['/login', '/login/help', '/login/reset']) {
      await page.goto(path);
      await expect(page.locator('main.login-card > p.sr-only').first()).toHaveText('DOSA');
      const box = await page.evaluate(() => {
        const card = document.querySelector<HTMLElement>('main.login-card')!;
        const logo = getComputedStyle(card, '::before');
        const cardStyle = getComputedStyle(card);
        const content = card.clientWidth - parseFloat(cardStyle.paddingLeft) - parseFloat(cardStyle.paddingRight);
        const [, sizeH] = logo.backgroundSize.split(' ');
        return {
          image: logo.backgroundImage,
          boxWidth: parseFloat(logo.width),
          boxHeight: parseFloat(logo.height),
          renderedHeight: parseFloat(sizeH),
          content,
          pageScroll: document.documentElement.scrollWidth - document.documentElement.clientWidth
        };
      });
      const url = /url\("?([^")]+)"?\)/.exec(box.image)?.[1];
      expect(url, `${path} at ${width}px: the card has no logo image`).toBeTruthy();
      const svg = await (await page.request.get(url!)).text();
      const [, , , vbW, vbH] = /viewBox="([\d.]+) ([\d.]+) ([\d.]+) ([\d.]+)"/.exec(svg)!.map(Number);
      const outer = Number(/<g transform="scale\(([\d.]+)\)">/.exec(svg)?.[1] ?? 1);
      const word = Number(/translate\(5\.93 42\.00\) scale\(([\d.]+) -/.exec(svg)![1]);
      const renderedWidth = box.renderedHeight * (vbW / vbH);
      const capPx = (LOGOGRID_CAP_UNITS * word * outer / vbH) * box.renderedHeight;
      test.info().annotations.push({ type: 'logo', description: `${path} ${width}px ${url} ${renderedWidth.toFixed(0)}x${box.renderedHeight}px, small-word cap ${capPx.toFixed(2)}px, card content ${box.content}px` });

      expect.soft(capPx, `${path} at ${width}px: the small words' cap height`).toBeGreaterThanOrEqual(LOGOGRID_MIN_CAP_PX);
      expect.soft(box.boxWidth, `${path} at ${width}px: the logo band is wider than the card`).toBeLessThanOrEqual(box.content + 0.5);
      expect.soft(renderedWidth, `${path} at ${width}px: the logo is clipped by its band`).toBeLessThanOrEqual(box.boxWidth + 0.5);
      expect.soft(box.renderedHeight, `${path} at ${width}px: the logo is clipped by its band`).toBeLessThanOrEqual(box.boxHeight + 0.5);
      expect.soft(box.pageScroll, `${path} at ${width}px scrolls sideways`).toBeLessThanOrEqual(0);
    }
  });
}

// A phone on its side is wide but short: the logo band must shrink there so the
// sign-in form is on screen without scrolling. The help page is long text, so
// there only its heading and the start of its explanation must be in view.
for (const [width, height] of [[740, 360], [844, 390]]) {
  test(`at ${width}x${height} (landscape phone) the sign-in controls are on screen`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const targets: Array<[string, (p: typeof page) => ReturnType<typeof page.locator>]> = [
      ['/login', p => p.getByRole('button', { name: 'Login', exact: true })],
      ['/login/help', p => p.locator('main.login-card > p').nth(1)],
      ['/login/reset', p => p.getByRole('link', { name: 'Back to sign in' })]
    ];
    for (const [path, target] of targets) {
      await page.goto(path);
      const box = await target(page).boundingBox();
      expect(box, `${path} at ${width}x${height}: target not rendered`).not.toBeNull();
      const bottom = box!.y + box!.height;
      test.info().annotations.push({ type: 'fold', description: `${path} ${width}x${height}: target bottom ${bottom.toFixed(0)}px of ${height}px` });
      expect.soft(bottom, `${path} at ${width}x${height}: ends below the fold`).toBeLessThanOrEqual(height);
      if (path === '/login') {
        for (const name of ['Email', 'Password']) {
          const field = await page.getByLabel(name, { exact: true }).boundingBox();
          expect.soft(field!.y + field!.height, `${name} at ${width}x${height} below the fold`).toBeLessThanOrEqual(height);
        }
      }
    }
  });
}
