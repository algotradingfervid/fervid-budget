import { defineTutorial, say, act, expect, type Tut } from './tutorial';
import { listCard } from './cards';
import { companyAfter } from './state';
import { admin, series, vendors, videos, type Vendor } from './story';

/** Video 6 — the script with its reasons is scripts/06-vendors.md. */

const [deccan, sahyadri, kulkarni] = vendors;

const why = (active?: number) =>
  listCard({
    eyebrow: 'The vendor master',
    heading: 'Set up once, used everywhere',
    columns: 1,
    active,
    items: [
      { title: 'Picked from a list', text: 'The same name on every request, so reports add up what each vendor was paid.' },
      { title: 'Bank details kept safe', text: 'Never shown on, or typed into, the request form.' },
      { title: 'Retire, don’t delete', text: 'Inactive vendors leave new requests and stay on old ones.' }
    ]
  });

const TDS_LABEL: Record<string, string> = {
  '194C': '194C — contractors',
  '194J': '194J — professional',
  '194Q': '194Q — purchase of goods'
};
const TYPE_LABEL = { company: 'Company', proprietor: 'Proprietor', individual: 'Individual' };

const f = (t: Tut, id: string) => t.page.locator(`#${id}`);

async function signInOnCamera(t: Tut) {
  await t.type(t.page.getByLabel('Email'), admin.email);
  await t.type(t.page.getByLabel('Password'), admin.password);
  await t.click(t.page.getByRole('button', { name: 'Login' }));
  await expect(t.page.getByRole('heading', { name: `Good day, ${admin.name}` })).toBeVisible();
}

/** Glides to a field and fills it in one go, for the details the narration does not dwell on. */
async function quick(t: Tut, id: string, value: string) {
  await t.moveTo(f(t, id));
  await f(t, id).fill(value);
  await t.pause(0.15);
}

async function quickContact(t: Tut, v: Vendor) {
  await quick(t, 'v-person', v.contactPerson);
  await quick(t, 'v-phone', v.phone);
  await quick(t, 'v-email', v.email);
  await quick(t, 'v-addr', v.address);
  await quick(t, 'v-city', v.city);
  await quick(t, 'v-state', v.state);
  await quick(t, 'v-code', v.stateCode);
}

/**
 * Under the transition card: a blank Add vendor form with everything filled
 * in except Type, TDS section and Default TDS rate, which are chosen on camera.
 */
async function prefill(t: Tut, v: Vendor) {
  await t.goto('/vendors/new');
  const values: [string, string][] = [
    ['v-name', v.name], ['v-short', v.shortName], ['v-cat', v.categories], ['v-gst', v.gstin], ['v-pan', v.pan],
    ['v-person', v.contactPerson], ['v-phone', v.phone], ['v-email', v.email], ['v-addr', v.address],
    ['v-city', v.city], ['v-state', v.state], ['v-code', v.stateCode],
    ['b-name', v.bank.accountName], ['b-acc', v.bank.accountNumber], ['b-ifsc', v.bank.ifsc],
    ['b-bank', v.bank.bankName], ['b-branch', v.bank.branch], ['b-terms', String(v.paymentTermsDays)]
  ];
  for (const [id, value] of values) await f(t, id).fill(value);
  await f(t, 'b-mode').selectOption(v.defaultMode);
  await f(t, 'v-type').evaluate((el) => el.scrollIntoView({ block: 'start' }));
  await t.page.evaluate(() => window.scrollBy(0, -140));
}

async function saveVendor(t: Tut, v: Vendor) {
  await t.click(t.page.getByRole('button', { name: 'Save vendor' }));
  await expect(t.page).toHaveURL(/\/vendors\/\d+$/);
  await expect(t.page.getByRole('heading', { name: v.name })).toBeVisible();
}

/** On camera: the type, the TDS section and the rate, then save. */
async function finishVendor(t: Tut, v: Vendor) {
  await t.unring();
  if (v.type !== 'company') await t.select(f(t, 'v-type'), TYPE_LABEL[v.type]);
  await t.select(f(t, 'v-tds'), TDS_LABEL[v.tdsSection]);
  await t.type(f(t, 'v-rate'), v.tdsRate);
  await saveVendor(t, v);
}

defineTutorial({
  number: 6,
  slug: videos[5].slug,
  title: videos[5].title,
  summary:
    'Why vendors are set up once in the vendor master, adding three vendors with their type, TDS section and default rate, and adding bank details: the checks the app applies and who is allowed to see them.',
  bullets: [
    'Understand why vendors are set up once, in one place',
    'Add Sunrise Infra’s three vendors, with their tax details',
    'Add bank details, and see how the app guards them'
  ],
  intro: [
    `Welcome back to ${series.title}.`,
    'In this video, you add the companies Sunrise Infra pays, with their tax details and their bank details.'
  ],
  setup: (page) => companyAfter(page, 5),
  scenes: [
    {
      title: 'Why vendors are set up once',
      before: (t) => t.overlay({ panel: why() }, 0, true),
      steps: [
        say(
          'A vendor is anyone the company pays who is not an employee: a supplier, a contractor, or a consultant.',
          'You set up each vendor once, here, instead of typing their details into every request.'
        ),
        act((t) => t.showPanel(why(0))),
        say('Your team then picks the vendor from a list, so the name is the same every time, and reports can add up what you paid.'),
        act((t) => t.showPanel(why(1))),
        say('The bank details stay here, off the request form. Nobody raising a request ever sees an account number.'),
        act((t) => t.showPanel(why(2))),
        say('And a vendor you stop using is marked inactive. Old requests keep the name.')
      ]
    },
    {
      title: 'Adding your first vendor',
      steps: [
        say('Sign in, then open Vendors, under Masters in the menu.'),
        act(async (t) => {
          await signInOnCamera(t);
          const link = t.page.locator('aside.sidebar a[href="/vendors"]');
          await t.scrollTo(link);
          await t.click(link);
          await expect(t.page.getByRole('heading', { name: 'Vendors', exact: true })).toBeVisible();
          await t.ring(t.page.locator('p.sub'), 6);
        }),
        say('The list is empty, so select Add vendor.'),
        act(async (t) => {
          await t.unring();
          await t.click(t.page.getByRole('link', { name: /Add vendor/ }));
          await expect(f(t, 'v-name')).toBeVisible();
          await t.ring(t.page.locator('label[for="v-name"], label[for="v-type"]').locator('xpath=..'), 4);
        }),
        say('Only the vendor name and the type are required. Everything else can be filled in later.'),
        act(async (t) => {
          await t.unring();
          await t.type(f(t, 'v-name'), deccan.name);
          await t.ring(f(t, 'v-name'));
        }),
        say(
          'The name must be unique.',
          'Capitals, full stops, and an ampersand for the word “and” do not make a new name, so nobody adds the same vendor twice.'
        ),
        act(async (t) => {
          await t.unring();
          await quick(t, 'v-short', deccan.shortName);
          await quick(t, 'v-cat', deccan.categories);
          await t.moveTo(f(t, 'v-type'));
          await t.ring(f(t, 'v-type'));
        }),
        say('Deccan Cement is a company, so Type stays at Company.', 'Next, the GSTIN and the PAN, from their invoice.'),
        act(async (t) => {
          await t.unring();
          await quick(t, 'v-gst', deccan.gstin);
          await quick(t, 'v-pan', deccan.pan);
          await t.moveTo(f(t, 'v-tds'));
          await t.ring(f(t, 'v-tds'));
        }),
        say(
          'TDS means tax deducted at source: the part of a payment the company holds back for the government.',
          'Cement is a purchase of goods, so the section is 194Q, at 0.1 per cent.'
        ),
        act(async (t) => {
          await t.unring();
          await t.select(f(t, 'v-tds'), TDS_LABEL[deccan.tdsSection]);
          await t.type(f(t, 'v-rate'), deccan.tdsRate);
          await t.ring(t.page.getByText('Recorded for reference only.'), 6);
        }),
        say('The rate is only a reminder for accounts. The app never works out the tax itself.', 'Then fill in the contact details.'),
        act(async (t) => {
          await t.unring();
          await quickContact(t, deccan);
        })
      ]
    },
    {
      title: 'Bank details, and who can see them',
      before: async (t) => {
        await t.page.locator('fieldset', { hasText: 'Payment details — restricted' }).evaluate((el) => el.scrollIntoView({ block: 'start' }));
      },
      steps: [
        act(async (t) => {
          await t.moveTo(t.page.locator('.banner.locked'));
          await t.ring(t.page.locator('.banner.locked'), 4);
        }),
        say(
          'The bank details have a padlock: they need their own permission. Out of the box, only administrators can change them.',
          'Accounts and the Accounts Manager can see them when they pay, but cannot change them. You choose who else may, on Roles & permissions.'
        ),
        act((t) => t.unring()),
        say('Type the account details exactly as on the vendor’s bank letter.'),
        act(async (t) => {
          await quick(t, 'b-name', deccan.bank.accountName);
          await t.type(f(t, 'b-acc'), deccan.bank.accountNumber);
          // One zero left out on purpose, to show the check.
          await t.type(f(t, 'b-ifsc'), 'HDFC001234');
          await t.ring(f(t, 'b-ifsc'));
        }),
        say('This IFSC is missing a zero. Let us save, and see what happens.'),
        act(async (t) => {
          await t.unring();
          await quick(t, 'b-bank', deccan.bank.bankName);
          await quick(t, 'b-branch', deccan.bank.branch);
          await t.select(f(t, 'b-mode'), deccan.defaultMode);
          await quick(t, 'b-terms', String(deccan.paymentTermsDays));
          await t.click(t.page.getByRole('button', { name: 'Save vendor' }));
          await expect(t.page.getByRole('alert')).toContainText(/an IFSC is four letters/i);
          await expect(f(t, 'v-tds')).toHaveValue(deccan.tdsSection);
          await expect(f(t, 'b-acc')).toHaveValue(deccan.bank.accountNumber);
          await t.ring(t.page.getByRole('alert'), 4);
        }),
        say(
          'The app refuses, says exactly what is wrong, and keeps everything else you typed.',
          'An IFSC has a fixed shape, and an account number must be nine to eighteen digits, so typing slips are caught before any money moves.'
        ),
        act(async (t) => {
          await t.unring();
          await t.scrollTo(f(t, 'b-ifsc'));
          await t.type(f(t, 'b-ifsc'), deccan.bank.ifsc);
          await saveVendor(t, deccan);
          const history = t.page.getByRole('link', { name: 'History' });
          await t.moveTo(history);
          await t.ring(history, 4);
        }),
        say(
          'Saved. If these bank details change later, the Accounts Managers and administrators get a notice in the app.',
          'For thirty days after a change, whoever pays this vendor must tick a box to confirm the new details with the vendor.'
        ),
        say('History will show which details changed, and who changed them, but never the numbers.'),
        act((t) => t.unring())
      ]
    },
    {
      title: 'A contractor: Sahyadri Earthmovers',
      before: (t) => prefill(t, sahyadri),
      steps: [
        act(async (t) => {
          await t.moveTo(f(t, 'v-type'));
          await t.ring(t.page.locator('#v-type, #v-tds, #v-rate'), 4);
        }),
        say(
          'Sahyadri Earthmovers is already filled in, the same way. Only the type and the tax section differ.',
          'It has one owner, so it is a Proprietor. Machine hire with operators is contract work: section 194C, at one per cent.'
        ),
        act((t) => finishVendor(t, sahyadri))
      ]
    },
    {
      title: 'A professional firm: Kulkarni and Associates',
      before: (t) => prefill(t, kulkarni),
      steps: [
        act(async (t) => {
          await t.moveTo(f(t, 'v-tds'));
          await t.ring(t.page.locator('#v-tds, #v-rate'), 4);
        }),
        say('Last, the chartered accountants, Kulkarni and Associates. Their fees are professional fees: section 194J, at ten per cent.'),
        act((t) => finishVendor(t, kulkarni))
      ]
    },
    {
      title: 'Your vendor list',
      before: (t) => t.goto('/vendors'),
      steps: [
        act(async (t) => {
          await expect(t.page.locator('table.t-cards tbody tr')).toHaveCount(3);
          await t.moveTo(t.page.locator('table.t-cards tbody tr').first(), { dx: 120 });
          await t.ring(t.page.locator('table.t-cards tbody'), 4);
        }),
        say('All three vendors are now listed, with their type, GSTIN and city.'),
        act(async (t) => {
          await expect(t.page.locator('p.sub')).toContainText('3 active · 0 missing a GSTIN');
          await t.moveTo(t.page.locator('p.sub'));
          await t.ring(t.page.locator('p.sub'), 6);
        }),
        say('The line at the top counts them: three active, none missing a GSTIN.'),
        act(async (t) => {
          const status = t.page.locator('table.t-cards thead th').filter({ hasText: 'Status' });
          await t.moveTo(status);
          await t.ring(status, 4);
        }),
        say('To retire a vendor later, set Status to Inactive. They leave new requests, and stay on old ones.'),
        act((t) => t.unring())
      ]
    }
  ],
  recap: [
    'Saw why vendors are set up once, not typed into every request',
    'Added three vendors, with their type, TDS section and default rate',
    'Added bank details, and saw the checks that catch typing slips',
    'Learned who can see bank details, and what happens when they change'
  ],
  outro: [
    'In this video, you added three vendors, with their tax and bank details, and saw how the app guards them.',
    'Next: recoverable categories and notifications. See you there.'
  ],
  next: { n: 7, title: videos[6].title }
});
