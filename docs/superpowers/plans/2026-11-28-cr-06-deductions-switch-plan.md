# CR-06: the "deductions applicable" switch on Accounts review

> **For whoever picks this up:** this plan was written to outlive the session that wrote it. It holds everything needed to build CR-06 without the original conversation. Run it after **bug-hunt round 1 has fully merged to main**, and before round 2 hunting starts. Round-1 status is in `docs/bughunt/ROUNDS.md` and `.work/bughunt/r1-tasks.md`. Build with the usual rules: a fresh agent builds it, tests come first, a fresh reviewer checks it, the lead merges, and a narrated video is made (memory: develop-via-fresh-agent, demo-video-per-change).

**Requested by:** the user, 2026-11-28, after watching `output/demo-videos/CR-0305-accounts-manager-demo.mp4`.

## The problem

The user's words: when the Accounts Manager reviews a statutory payment (paying TDS or GST to the government, for example), the review screen shows a TDS deduction row. TDS isn't always applicable, so a radio button saying whether deductions apply would be better.

The facts in the code (main after round 1):

- A deduction was never actually required. `postedLines` (`internal/app/accounts_review.go`, around line 450) drops a row left wholly blank, and `store.ValidateDeductions` accepts an empty list. So a review with an untouched row already pays the full amount.
- The screen always *opens* with a TDS row:
  - `savedOrSuggestedLines` (around line 382) returns `[{Kind:"tds"}]` when there are no saved lines and no vendor suggestion.
  - The refused-form re-render (around line 556) and the "Add a deduction" partial (around line 633) also start a TDS row.
- That happens for every request, statutory ones included, so a deduction looks mandatory.
- The requester never enters TDS; the user has confirmed this. The vendor master's optional TDS section and rate only pre-fill a *suggestion* on the review screen.

## The decision, made by the lead (the user delegated UI/UX decisions)

At the top of the Deductions fieldset on `/requests/{id}/accounts-review`, add a required radio group named `deductions`:

- `( ) No deductions — transfer the full amount` (value `none`)
- `( ) Deduct from this payment` (value `deduct`)

| Rule | Behaviour |
|---|---|
| D1, default | `deduct` only when the review would pre-fill lines, meaning there are saved lines (a kept draft) or a vendor-master suggestion (`vendorTDS` ok). Otherwise `none`. Statutory requests (`req.Type == "statutory"`) always default to `none`. **Amended by the lead on 2026-11-28:** saved or pending lines win for every request type, statutory included, so they are never hidden and then cleared on approve. The order is: saved or pending lines → `deduct`; else a vendor suggestion → `deduct`, except for statutory requests, which get no vendor suggestion; else `none`. |
| D2, `none` chosen | The rows, the "Add a deduction" button and the suggestion hint are hidden. They stay in the DOM so switching back keeps what was typed. The net block shows gross = net. On submit the server **ignores every posted `ded_*` field** and saves zero lines, replacing any saved draft. |
| D3, `deduct` with no non-blank line | Refuse with the field-level message "Add a deduction, or choose No deductions." Keep the form values, follow the existing review error pattern, and focus the first row. |
| D4, missing or unknown value | Treat as a validation error ("Choose whether to deduct anything from this payment."). Never guess. |
| D5, re-review after an instalment (R1-10) | Same switch. The default comes from D1 using the *pending* lines only. Deductions already applied to earlier payments stay read-only history and don't count. |
| D6, accessibility | A `fieldset` with a `legend`, native radios, and a label tied to each radio. The JS toggle sets `hidden` and `aria-hidden` on the editor. Without JS, the editor stays visible and D2/D3 still apply server-side. |
| D7, no other screens | No change to the request page, payment entry or the store's deduction model; only the review form's input and handling change. An editor with no lines always renders one blank TDS row, so the form still works without JavaScript. The JS hides the whole editor under `none`. The server ignores that row under `none` (D2) and treats it as "no line" under `deduct` (D3). This was decided by the lead on 2026-11-28 when approving the mock-up. |

## Files

The approximate line numbers are from main after round 1; grep to confirm.

- `internal/app/accounts_review.go`:
  - `savedOrSuggestedLines`: also return the default choice.
  - `AccountsReviewView`: add `Deduct bool` (the chosen or default state).
  - The approve handler: read `r.FormValue("deductions")` and apply D2, D3 and D4 before `postedLines` is used.
  - Re-render paths, around lines 550–560: keep the posted choice.
- `internal/app/templates/accounts_review.html`: the radio group at the top of the Deductions fieldset. Wrap the rows, hint and add button in `<div data-deductions-editor>`.
- `web/static/fervid-app.js`: the toggle. When the choice changes, show or hide the editor; when switching to `deduct` with zero rows, add one empty TDS row (reuse the existing add-row path). Recompute the live net, which is 0 deductions when `none`.
- `web/static/fervid-ds.css`: only if the radio row needs layout. Use existing DS classes first, then check that the `{` and `}` counts balance.
- **Tests (new files):**
  - `internal/app/cr06_deductions_switch_test.go`
  - `tests/e2e/cr06-deductions-switch.spec.ts`
- **Mock-up:** `mockups/change-requests/cr-06-deductions-switch.html`. **Approved by the lead on 2026-11-28.** Build to match it:
  - On a re-review, the history of earlier deductions sits above the switch.
  - The D3 error gets its own element. Don't use `[data-line-hint]`, which the JS rewrites.
  - Approve is not disabled for D3.
  - The switch uses the DS `.choice` radio cards under the existing Deductions legend.
  - The editor wrapper is `data-deductions-editor`.
- **Demo:** `tests/demo/cr06-deductions-switch-demo.spec.ts`. The output is `output/demo-videos/CR-06-deductions-switch-demo.mp4`, made with `tests/demo/make-video.py` as described in `tests/demo/README.md`.

## Tasks (TDD; one implementer, the work is small and in one area)

1. **Mock-up.** Draw both states (none and deduct) on desktop and phone, including the D3 error state. The lead approves it.
2. **Failing tests first, in Go, in `cr06_deductions_switch_test.go`.** Each test below must fail on main before the fix.
   - `TestCR06StatutoryReviewDefaultsToNoDeductions`: a statutory request with no saved lines renders `value="none" checked` and no pre-filled TDS row.
   - `TestCR06VendorSuggestionDefaultsToDeduct`: a vendor with 194C at 2% renders `deduct` checked with the suggested line. This is the positive control.
   - `TestCR06PlainRequestWithoutSuggestionDefaultsToNone`.
   - `TestCR06NoneIgnoresPostedLines`: post `deductions=none` together with a filled TDS line. The approval saves zero deductions, the net equals the gross, and an earlier saved draft is cleared.
   - `TestCR06DeductWithoutLinesIsRefused`: post `deductions=deduct` with only blank rows. Expect a 400 with "Add a deduction, or choose No deductions."; nothing is saved and the choice is kept.
   - `TestCR06DeductWithLinesSaves`: the positive control for the previous test.
   - `TestCR06MissingChoiceIsRefused`: a missing or unknown value gives a 400.
   - `TestCR06ReReviewAfterInstalmentUsesPendingLinesOnly`: after an instalment, the default is `none` when no pending lines exist, even though applied history exists.
3. **Implement D1–D7** in the files above, with the minimum change and no dead code.
4. **E2E test (`cr06-deductions-switch.spec.ts`).**
   - Toggling hides and shows the editor, and the live net updates.
   - `none` approves at the full amount; switching back to `deduct` keeps the typed lines.
   - The D3 error shows and the first row is focused.
   - Desktop and mobile projects.
5. **Gate**, on the implementer's own e2e port:
   - `make vet test`
   - `make test-race`
   - `npm run typecheck`
   - `FERVID_E2E_PORT=<port> make test-e2e`
   - A browser check at phone, tablet and desktop widths.
6. **Fresh reviewer.** Revert spot-checks on D2 (server ignores posted lines) and D3, then APPROVE or REQUEST CHANGES.
7. **Lead merge.** Merge main into the branch, then run the full gate including `make test-audit`, then merge `--no-ff` to main.
   - Grep the audit and e2e specs that drive the review form (`accounts-manager.spec.ts`, `accounts-review-client.spec.ts`, `r1-review-installment.spec.ts`, `audit-*`). Any spec that submits the review without the new `deductions` field must now choose one. Update those specs to pick `deduct` when they add lines and `none` otherwise. This is required by the new mandatory choice, not a weakening.
8. **Narrated video**, produced by a fresh agent. Show a statutory TDS payment defaulting to "No deductions", a vendor invoice defaulting to "Deduct" with the suggestion, the toggle, the D3 message, and approval at the full amount. Spot-check the frames, then give the user the MP4 path.
9. **Record it.** Add a line under "CR-06" in `docs/bughunt/ROUNDS.md` or the CR log, and update memory `qa-nov-2026-change-requests.md`. Don't deploy until the user says so.

## Out of scope

- Any change to how deductions are stored, copied to payments, or reported.
- Hiding the vendor master's TDS fields.
- Requester-side changes; the requester never sees deductions.
