import { test, expect } from './fixtures';

/**
 * R1 polish A, item 10 · a rate typed on the Accounts review form suggests
 * the deduction amount only when the server's ratePercent would accept it: a
 * plain decimal from 0 to 100, with a trailing % and spaces allowed. The
 * script's listeners are on the document, so a review row added to any page
 * that loads fervid-app.js is driven exactly as the real one is.
 */
test('a typed rate fills the amount only when it is a plain percentage', async ({ adminPage: page }) => {
  await page.goto('/');
  await page.evaluate(() => {
    const form = document.createElement('form');
    form.setAttribute('data-review-form', '');
    form.dataset.gross = '10000000'; // ₹1,00,000.00 in paise
    form.innerHTML = `<div class="ded-row">
        <select name="ded_kind"><option value="tds">TDS</option></select>
        <input name="ded_section" value="194C">
        <input name="ded_rate" aria-label="Rate">
        <input name="ded_amount" aria-label="Amount" value="5">
      </div>`;
    document.body.append(form);
  });
  const rate = page.locator('form[data-review-form] input[name="ded_rate"]');
  const amount = page.locator('form[data-review-form] input[name="ded_amount"]');

  for (const refused of ['1e2', '0x10', '150', '2 2', '-2', '.5']) {
    await rate.fill(refused);
    await expect(amount, `rate ${refused}`).toHaveValue('5');
  }

  // Positive controls: the spellings the server accepts.
  await rate.fill(' 3 % ');
  await expect(amount).toHaveValue('3,000');
  await rate.fill('2%');
  await expect(amount).toHaveValue('2,000');
  await rate.fill('100');
  await expect(amount).toHaveValue('1,00,000');
});
