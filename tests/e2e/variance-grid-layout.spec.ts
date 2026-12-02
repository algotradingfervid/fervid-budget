import type { Page } from '@playwright/test';
import { test, expect, createApprovedRequest, planHeads, publishMonthIfDraft, settlePayment, thisMonth, today } from './fixtures';

/*
 * The variance grid on a desktop: it scrolls sideways only when its content
 * really is wider than the card, every Due pill holds its own text, and the Due
 * cell fills its row (a Due cell shorter than its row left a pale bar under the
 * pill wherever a long head name made the row taller).
 *
 * The data is the user's report: a project with a head that has no budget and
 * a long name ("No planned spend"), and a head with a payment recorded. The grid
 * is searched down to this project, so amounts other specs leave in the shared
 * database cannot widen it. Collapsing and expanding the project must not move
 * the columns either.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'The matrix is the desktop view; each test sets its own viewport.');
});

async function vgridAddProjectAndHeads(page: Page, project: string, heads: string[]) {
  await page.goto('/projects');
  const projectForm = page.locator('form[action="/projects"]');
  await projectForm.getByLabel('Project name').fill(project);
  await projectForm.getByRole('button', { name: 'Add Project' }).click();
  for (const head of heads) {
    await page.goto('/heads');
    const headForm = page.locator('form[action="/heads"]');
    await headForm.getByLabel('Project').selectOption({ label: project });
    await headForm.getByLabel('Head name').fill(head);
    await headForm.getByRole('button', { name: 'Add Head' }).click();
  }
}

test('variance grid fits a desktop without sideways scroll and keeps Due pills inside their border', async ({ adminPage, runId }) => {
  const project = `Head Office ${runId}`;
  const paid = 'Naren D Advance for Expenses';
  const unplanned = 'Annual Offsite Accommodation and Ground Transport';
  await vgridAddProjectAndHeads(adminPage, project, [paid, unplanned]);
  const request = await createApprovedRequest(adminPage, runId, { amount: '2500.00', head: `${project} / ${paid}` });
  await settlePayment(adminPage, request.id, { amount: '2500.00', paidOn: today() });

  for (const width of [1440, 1280]) {
    await adminPage.setViewportSize({ width, height: 1000 });
    await adminPage.goto(`/grid?month=${thisMonth()}&q=${encodeURIComponent(runId)}`);
    // Remaining % was dropped: Remaining ₹ and the Used bar already say it.
    const headers = (await adminPage.locator('table.matrix.grid thead th').allTextContents()).map(h => h.trim());
    expect(headers, `${width}px grid still has a Remaining % column`).not.toContain('Remaining %');
    expect(headers).toEqual(['Project', 'Head', 'Due', 'Budget', 'Actual', 'Remaining ₹', 'Used', 'Status', 'Action']);
    const rowFor = (head: string) => adminPage.locator('table.matrix.grid tr.head', { has: adminPage.locator('.hname', { hasText: head }) });
    await expect(rowFor(paid).locator('.duepill')).toHaveText('Payment recorded');
    await expect(rowFor(unplanned).locator('.duepill')).toHaveText('No planned spend');

    const layout = await adminPage.evaluate(() => {
      const scroller = document.querySelector<HTMLElement>('.gridwrap .card.scroll')!;
      const pills = [...document.querySelectorAll<HTMLElement>('table.matrix.grid tbody td.due .duepill')].map(pill => {
        const range = document.createRange();
        range.selectNodeContents(pill);
        const text = range.getBoundingClientRect();
        const box = pill.getBoundingClientRect();
        return {
          label: pill.textContent,
          overflow: pill.scrollWidth - pill.clientWidth,
          textInside: text.left >= box.left - 0.5 && text.right <= box.right + 0.5
        };
      });
      const shortCells = [...document.querySelectorAll<HTMLElement>('table.matrix.grid tbody tr.head')].flatMap(row => {
        const cell = row.querySelector<HTMLElement>('td.due')!;
        const gap = row.getBoundingClientRect().bottom - cell.getBoundingClientRect().bottom;
        const display = getComputedStyle(cell).display;
        return gap > 1 || display !== 'table-cell' ? [`${row.querySelector('.hname')!.textContent}: ${display}, ${gap.toFixed(1)}px short`] : [];
      });
      return { scrollWidth: scroller.scrollWidth, clientWidth: scroller.clientWidth, pills, shortCells };
    });

    // Soft, so a failure reports every broken rule at both widths at once.
    expect.soft(layout.scrollWidth, `${width}px grid scrolls sideways (${layout.scrollWidth} > ${layout.clientWidth})`).toBeLessThanOrEqual(layout.clientWidth + 1);
    expect(layout.pills.length).toBeGreaterThan(0);
    for (const pill of layout.pills) {
      expect.soft(pill.overflow, `${width}px "${pill.label}" overflows its pill`).toBeLessThanOrEqual(0);
      expect.soft(pill.textInside, `${width}px "${pill.label}" text runs past the pill border`).toBe(true);
    }
    expect.soft(layout.shortCells, `${width}px Due cells that are not table cells filling their row`).toEqual([]);

    const columnWidths = () =>
      adminPage.locator('table.matrix.grid thead th').evaluateAll(cells => cells.map(cell => cell.getBoundingClientRect().width));
    const toggle = adminPage.locator('table.matrix.grid [data-project-toggle]', { hasText: project });
    const expanded = await columnWidths();
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    const collapsed = await columnWidths();
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const reopened = await columnWidths();
    for (const [name, after] of [['collapsed', collapsed], ['expanded again', reopened]] as const) {
      const moved = after.flatMap((w, i) => (Math.abs(w - expanded[i]) > 1 ? [`column ${i + 1}: ${expanded[i].toFixed(1)} -> ${w.toFixed(1)}`] : []));
      expect.soft(moved, `${width}px columns move when the project is ${name}`).toEqual([]);
    }
  }

  // Narrower than the table, the card scrolls sideways with Project and Head
  // pinned. The project row's pinned title must be exactly as wide as the head
  // rows' pinned cells, so it never covers the project's own totals.
  await adminPage.setViewportSize({ width: 1024, height: 1000 });
  await adminPage.goto(`/grid?month=${thisMonth()}&q=${encodeURIComponent(runId)}`);
  const scrolled = await adminPage.evaluate(() => {
    const scroller = document.querySelector<HTMLElement>('.gridwrap .card.scroll')!;
    scroller.scrollLeft = 150;
    const rightEdge = (cell: Element | null) => cell!.getBoundingClientRect().right;
    const headEdge = rightEdge(document.querySelector('table.matrix.grid tr.head td.head-col'));
    return {
      scrollLeft: scroller.scrollLeft,
      rows: [...document.querySelectorAll<HTMLElement>('table.matrix.grid tr.project-row')].map(row => {
        const amounts = [...row.querySelectorAll<HTMLElement>('td.num')].slice(0, 3);
        // A column that has scrolled under the head rows' pinned cells is
        // hidden on every row; one still right of them must show on this row too.
        const inView = amounts.filter(cell => {
          const box = cell.getBoundingClientRect();
          return box.left + box.width / 2 > headEdge + 1;
        });
        const covered = inView.flatMap(cell => {
          const box = cell.getBoundingClientRect();
          const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
          return hit && cell.contains(hit) ? [] : [['Budget', 'Actual', 'Remaining'][amounts.indexOf(cell)]];
        });
        return { stickyGap: rightEdge(row.querySelector('td.project-col')) - headEdge, inView: inView.length, covered };
      })
    };
  });
  expect(scrolled.scrollLeft, '1024px grid does not scroll sideways, so the check means nothing').toBeGreaterThan(0);
  expect(scrolled.rows.length).toBeGreaterThan(0);
  for (const row of scrolled.rows) {
    expect.soft(row.inView, '1024px no project total is right of the pinned columns').toBeGreaterThan(1);
    expect.soft(row.covered, '1024px project totals covered by the pinned title').toEqual([]);
    expect.soft(Math.abs(row.stickyGap), '1024px pinned project title wider than Project + Head').toBeLessThanOrEqual(1);
  }
});

// A locked month can no longer take a payment, so a head left unpaid there is
// closed, not overdue: a neutral "Not paid (closed)" pill that still fits its
// border. Reopening the month brings the red Overdue back.
test('a locked month shows an unpaid head as Not paid (closed), not Overdue', async ({ adminPage, runId }) => {
  // A past month no other spec writes into or locks.
  const month = '2023-08';
  const project = `Closed Office ${runId}`;
  const head = 'Duepill Rent';
  await vgridAddProjectAndHeads(adminPage, project, []);
  // A due day, so the open month shows Overdue before the lock.
  await adminPage.goto('/heads');
  const headForm = adminPage.locator('form[action="/heads"]');
  await headForm.getByLabel('Project').selectOption({ label: project });
  await headForm.getByLabel('Head name').fill(head);
  await headForm.getByLabel('Due day').fill('5');
  await headForm.getByRole('button', { name: 'Add Head' }).click();

  const lock = adminPage.getByRole('button', { name: 'Lock Month', exact: true });
  const unlock = adminPage.getByRole('button', { name: 'Unlock Month' });
  const unlockIfLocked = async () => {
    await adminPage.goto(`/grid?month=${month}`);
    if ((await unlock.count()) > 0) {
      await adminPage.getByLabel('Unlock reason').fill('Duepill reopen');
      adminPage.once('dialog', dialog => dialog.accept());
      await unlock.click();
      await expect(lock).toBeVisible();
    }
  };
  // The e2e server can keep its database between runs.
  await unlockIfLocked();
  try {
    // The sheet lists only the month's plan: put the head in it first.
    await planHeads(adminPage, month, [{ project, head }]);
    await adminPage.goto(`/budgets?month=${month}`);
    await adminPage.getByLabel(`Budget for ${project} / ${head}`).fill('1,000.00');
    await adminPage.getByRole('button', { name: 'Save Budgets' }).click();
    await expect(adminPage).toHaveURL(new RegExp(`/budgets\\?month=${month}`));
    // A month's first budget makes it a Draft; publish it so it counts and can be locked.
    await publishMonthIfDraft(adminPage, month);

    await adminPage.setViewportSize({ width: 1280, height: 1000 });
    const grid = `/grid?month=${month}&q=${encodeURIComponent(runId)}`;
    const pill = adminPage.locator('table.matrix.grid tr.head', { has: adminPage.locator('.hname', { hasText: head }) }).locator('.duepill');
    await adminPage.goto(grid);
    await expect(pill).toHaveText('Overdue');
    await expect(pill).toHaveClass(/\boverdue\b/);

    await adminPage.getByLabel('Lock reason').fill('Duepill close');
    adminPage.once('dialog', dialog => dialog.accept());
    await lock.click();
    await expect(unlock).toBeVisible();

    await adminPage.goto(grid);
    await expect(pill).toHaveText('Not paid (closed)');
    await expect(pill).toHaveClass(/\bclosed\b/);
    await expect(pill).not.toHaveClass(/\boverdue\b/);
    const look = await pill.evaluate(el => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const text = range.getBoundingClientRect();
      const box = el.getBoundingClientRect();
      const cell = el.closest('td')!.getBoundingClientRect();
      return {
        color: getComputedStyle(el).color,
        overflow: el.scrollWidth - el.clientWidth,
        inside: text.left >= box.left - 0.5 && text.right <= box.right + 0.5 && box.left >= cell.left && box.right <= cell.right
      };
    });
    const overdueColor = await adminPage.evaluate(() => {
      const probe = document.createElement('span');
      probe.className = 'duepill overdue';
      document.body.append(probe);
      const color = getComputedStyle(probe).color;
      probe.remove();
      return color;
    });
    expect(look.color, 'the closed pill is not the red Overdue colour').not.toBe(overdueColor);
    expect(look.overflow, 'Not paid (closed) overflows its pill').toBeLessThanOrEqual(0);
    expect(look.inside, 'Not paid (closed) runs past its pill or cell').toBe(true);
  } finally {
    await unlockIfLocked();
  }
});
