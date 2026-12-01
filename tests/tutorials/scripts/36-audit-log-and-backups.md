# Video 36 — Audit log and backups

Series: *Using DOSA day to day* (shown as video 16 of 16, the last) · Spec: `tests/tutorials/36-audit-log-and-backups.spec.ts`
Output: `output/tutorials/videos/36-audit-log-and-backups.*` · Port 4246 (round 2: 21112; round 4: 21201) · Target length: 4–6 minutes · No `next`:
the closing card says the series is complete.

For administrators. Setup video 8 showed the audit log (one Payment Request filter) and Create Backup briefly; this
goes deeper: the filters (Entity, Action, Actor, From/To, Reset), the plain-words change lines and Technical details, a record's own history (vendor
History tab, a request's History and conversation), who can see what, the nightly backup and retention, Readiness,
no download, and how a restore is done by whoever runs the server.

**Starting state** (`companyFor36` in `state-36.ts`, on top of `companyAfter(page, 8)` = the company as video 7
left it), all through the app's forms:
- Priya changes Sahyadri Earthmovers' bank details (new account at Axis Bank, `newBank36`).
- Priya raises this month's Pune Metro / Equipment hire budget from ₹6,00,000 to ₹7,50,000 (`budgetChange36`).
- The first request (`story.firstRequest`) runs as in video 8: Vikram raises it, Anita approves it, Meera reserves
  and pays it today (NEFT, fully settled).
- Last night's automatic backup: the app's own `--backup` command (what the nightly job runs) makes one, then the
  folder and its manifest are stamped 02:00 (the default `FERVID_BACKUP_HOUR`), today or, before 2 a.m.,
  yesterday. `serve.sh` sets the nightly hour to 23 so none appears mid-recording; this is the only file-level step.

**Ending state:** one more backup, made on camera. Nothing later depends on it (last video).

On camera as Priya: she is signed in under the Step 2 card (a typed sign-in made the first cut too long). Filesystem paths, `fervid.db` and `FERVID_*` names on the Backups screen
are blurred on every load (`blurServerDetails`, the approach of video 8: every `code` and `pre` in `main` on
/backups). Backup rows and backup audit lines now show only the folder name, so nothing else is blurred.

## Scenes and narration

Title card: intro — "Welcome to the last video in this series. It is for administrators." / "You will use the
audit log to find who changed something, and when, and then look after your backups."

1. **Two questions only you can answer** (card: *Who changed this, and when?* / *Can we get our records back?*,
   lit in turn) → "Both are answered in the Admin part of the menu, so here we are signed in as Priya Sharma,
   the administrator." 
2. **The audit log** — (signed in under the card) scroll the menu to Admin, select *Audit log*; ring the column headings (When, Actor, Entity, Action,
   Summary); "no screen to change or delete it"; ring the *Logged in* rows: sign-ins are recorded too, with the address they came from ("· From …"), so filters matter.
3. **Find a change with the filters** — Entity *Vendor*, Action *Updated*, *Filter* → one row "Updated vendor
   Sahyadri Earthmovers; changed where the vendor is paid" by Priya. Ring its change line "Where the vendor is paid
   changed: account number, IFSC, bank name. …" — account numbers are never copied into the log. Ring the closed
   *Technical details* (the stored record, for whoever supports DOSA; rarely needed; not opened). Then Entity *Budget* (Action still *Updated*), *Filter* → one row,
   summary "Pune Metro Package 4 / Equipment hire …: ₹6,00,000.00 → ₹7,50,000.00". Then *Reset*, Actor "Meera",
   *Filter* → her four rows: Logged in, Reserved, Created (payment), Settled. Ring the payment row's change lines
   (screen labels: Amount, Payment mode, Reference number …). From and To mentioned.
4. **A record's own history** — Sahyadri's vendor record → *History* tab → *Details*: "Where the vendor is paid changed:
   account number, IFSC, bank name. Bank and UPI values are kept out of the audit log." Then *All requests* → the request → *History and conversation*.
5. **Who can see what** (card, three items): only Admin by default; *Audit · view* can be given to another role on Roles; such a
   reader sees request/payment rows only for records they can open; a request's history is open to everyone who
   can see the request.
6. **Backups** — the 02:00 automatic row; full copy of everything incl. attachments; nightly; kept 30 days daily plus
   one a month for 12 months (defaults). *Create Backup* → new row at top; *Readiness* "Files present ·
   not restore-tested"; ring the two paragraphs "Backups are kept on the application server. Operator: …" and "To get a copy, ask the operator:
   there is no download here, because a backup holds password hashes and bank details"; ask them to copy one
   somewhere safe every week.
7. **How a restore works** — not a button; ring the closed *Operator restore command* — for whoever runs the server,
   DOSA stopped; then ring the closed disclosure *For the operator: restore safely* (left closed on camera: it holds
   the server path and the operator's steps). Narration: it is for the operator; agree with them which backup to use
   (later work is lost); afterwards you sign in and check totals, requests and documents. The steps themselves are
   not walked through on screen (fix4 moved them behind the disclosure).

Recap card (no next): four ticks; "That completes the series: Using DOSA day to day." Outro: "You can now answer who
changed what, and when, and you know your records are safe, and how to get them back." / "That completes the
series on using DOSA day to day. Thank you for watching."

## Facts checked in the running app (port 4246, after `companyFor36`) and code

- Menu: **Admin** group holds **Audit log** (`/audit`) and **Backups** (`/backups`) (`nav.go`). Out of the box only
  the Admin role has `audit:view`, `backup:view`, `backup:create` (checked in the roles tables of a fresh database);
  Roles lists them as *Audit · view*, *Backup · view*, *Backup · create*.
- **Audit Log** (eyebrow *Evidence*, sub "Review who changed financial records, when, and why."): filters **Entity**
  (All, Payment Request, Payment, Budget, … Vendor …, Backup), **Action** (All, Created, Updated, …, Logged in…),
  **Actor** (placeholder *Name*; substring, case-insensitive), **From**, **To**, **Filter**, **Reset**. Columns
  When, Actor, Entity, Action, Summary; newest first; 100 a page with Newer/Older links. Only `GET /audit` exists:
  no edit or delete route. Sign-ins are written as *Logged in*.
- Each row shows readable change lines ("Label: old → new", `ul.audit-changes`) under the summary; the stored
  JSON is under a closed **Technical details** (`details.audit-raw`). Sign-in rows end "· From <address>". A
  vendor row stores no bank values, only which parts changed (`vendorAuditChanges` in `audit_text.go`): "Where the
  vendor is paid changed: account number, IFSC, bank name. Bank and UPI values are kept out of the audit log."
  Budget update summary: "Pune Metro Package 4 / Equipment hire 2026-12: ₹6,00,000.00 → ₹7,50,000.00", line
  "Amount: ₹6,00,000.00 → ₹7,50,000.00". Payment line labels: Head, Paid on, Amount, Paid to, Payment mode, Invoice
  number, Reference number, Entered by, Request, Settlement, Deductions.
- Restricted readers (`auditReader`, `store.AuditReader`): rows about requests and payments are hidden unless the
  reader can open them; every other row is shown.
- Vendor tabs **Record / Requests / Payments / History** (History needs `audit:view`); History columns When, By,
  Change, with *Details*. Since fix4 the vendor's create row reads "Type: “Company” | Status: “Active” | Payment
  details given: account number, IFSC." (not a change); the video opens only the Updated row. Request history orders
  same-second lines by audit row (an attachment follows the submit); the video names submit, approve, reserve, settle. Request page: **History and conversation**, "Everyone who can see this request sees this
  whole stream".
- **Backups** (eyebrow *Operations*): **Create Backup**; "Backups are kept on the application server. Operator: Priya
  Sharma · email" (no path shown); "To get a copy, ask the operator: there is no download here, because a backup holds password
  hashes and bank details. …"; Backup folder column shows only the folder name; columns Created, Backup folder, Readiness, Recovery; Readiness **Files present · not
  restore-tested**; Recovery **Operator restore command** (details: "Run on the server as the account the
  application runs as, with the application stopped; the restore refuses to start while the database is in use.");
  a closed disclosure **For the operator: restore safely** (`details#recovery-instructions`, fix4) holding "Stored on
  the application server: <path>" and six steps (1: agree the recovery point, newer changes replaced; 6: restart,
  sign in and verify totals, requests and attachments). No download route exists (`routes.go`: only
  `GET /backups`, `POST /backups`).
- Nightly backup: `store.DailyBackup`, once a day after `FERVID_BACKUP_HOUR` (default 2); retention
  `FERVID_BACKUP_KEEP_DAYS` 30, `FERVID_BACKUP_KEEP_MONTHS` 12 (`config.go`, `PruneBackups`). A manual backup also
  prunes and is audited.
- Restore is `server --restore <folder>` (`cmd/server/main.go`), run by the operator with the app stopped; nothing
  in the web app restores. The recording never restores.
