# Writing a manual page

Every page is one `.mts` file under `content/<section>/<slug>.mts`, default-exporting a
`Page`. The slug, title and summary are fixed in `site.mts` — copy them exactly; the build
refuses a file whose declared `section`/`slug` disagree with where it sits.

```ts
import { page, prose, section, shot, steps, note, warning, tip, table, fields, faq } from '../../schema.mts';

export default page({
  section: 'requester',
  slug: 'raising-a-request',
  title: 'Raising a request',        // exactly as site.mts has it
  summary: '…',                      // exactly as site.mts has it
  blocks: [ /* … */ ],
});
```

## The blocks

| Helper | Use it for |
|---|---|
| `prose('…')` | Paragraphs. A blank line inside the string starts a new paragraph. |
| `section('…')` | An `h2`. Use these to break a page into parts. |
| `subsection('…')` | An `h3` inside a section. Never skip from `section` to nothing. |
| `shot('id', 'caption')` | A screenshot. The id must exist in `assets/shots.json`. |
| `steps([{text, note?, shot?}])` | A numbered procedure. One action per step. |
| `note/warning/tip('text', 'optional title')` | An aside. `warning` is for things that cannot be undone. |
| `table(headers, rows, caption?)` | Any table. Every row must have as many cells as there are headers. |
| `fields([{name, required, note}])` | A form-field reference. |
| `faq([{q, a}])` | Troubleshooting pairs at the end of a page. |

## Markup inside text

Only four things, and nothing else — no raw HTML, it will be escaped and shown literally.

- `**bold**` — for control labels the reader must find on screen: **Approve request**
- `*italic*` — for emphasis, sparingly
- backtick-wrapped text — for literal values, statuses and field names
- `[label](page:section/slug)` — a link to another manual page. The build fails on an
  unknown target, so you cannot link to a page that does not exist. Add `#heading-id` to land
  on one heading — `[the tabs](page:requester/tracking-your-requests#the-four-tabs)`; the build
  also fails if that page has no heading with that id.

> **Escape every backtick you write in prose.** Page text is written inside a backtick
> template literal, so a bare backtick ends the string and breaks the file. Write `\``
> (backslash backtick) each time:
>
> ```ts
> prose(`The request stays at \`pending\` until somebody decides it.`)
> ```
>
> This is the single most common way a content file fails to compile. If `npx tsc --noEmit`
> reports `TS1005: ',' expected` or node reports `ERR_INVALID_TYPESCRIPT_SYNTAX`, an
> unescaped backtick is why.

External links use a full `https://` URL. Anchors use `#the-heading-id`.

## The rules that matter

**1. Describe only what the screenshot actually shows.** This is the one rule that makes the
manual trustworthy. If you are writing about a screen, open its PNG under
`docs/manual/assets/shots/<id>.png` and look at it. Do not describe a button because a
similar product has one.

**2. Verify anything you assert about behaviour.** The code is the source of truth. Screen
HTML is in `internal/app/templates/*.html`, one file per feature (there is no `web/templates/`
directory); the route table and the permission each URL needs are in `internal/app/routes.go`;
refusal messages and business rules live in the `internal/store` package (for example
`request_validation.go`, `request_transitions.go`, `accounts_queue.go`, `payments.go`).
`docs/ARCHITECTURE.md` maps the rest. You may query the live dataset read-only:

```
sqlite3 -readonly "data/fervid.db" "select …"
```

**3. Mark what you could not confirm.** Write it plainly in the text — "this depends on how
your organisation has configured X" — rather than guessing. Never invent a field name, a
button label, a status or a message.

**4. Write for somebody doing the job, not reading a spec.** Short sentences. Say what the
reader does and what happens as a result. Prefer "Select **Approve request**" to "The
approve action may be invoked".

**5. Do not promise behaviour you have not seen.** If a screen's content depends on
permissions or record state, say so.

## Voice

Match the house style. Plain British English, second person, present tense. No exclamation
marks, no "simply", no "just", no "easily" — if it were easy the reader would not be reading.
Money is written as `₹80,700.00`. Statuses are written in code font in their literal form
(`partial_review`) when naming the value, and in prose form ("under review") when describing
it to a reader.

Use they/them for any person you refer to generically.

## Change the source, never the published HTML

`docs/manual/` is build output. Edit the `.mts` file and rebuild; a change made directly in the
HTML is silently undone by the next build.

Screenshots come from `make manual`, which first runs the capture in
`tests/manual/capture.spec.ts` against an already running server with the full demo dataset
(it does not start one). To capture against a copy of that dataset on another port, start the
server with `FERVID_ADDR=127.0.0.1:<port>` and, because it is plain HTTP on your machine,
`FERVID_SECURE_COOKIES=false` (otherwise every sign-in is refused as a cross-origin post), then
run the capture with `FERVID_MANUAL_PORT=<port>`.

The capture signs in once per shot, about a hundred times from one address, which trips the
sign-in throttle part-way through. Start the capture server with `FERVID_LOGIN_LIMIT_PER_IP` and
`FERVID_LOGIN_LIMIT_GLOBAL` (and `FERVID_LOGIN_LIMIT_PER_ACCOUNT`) raised (for example to `100000`) or most shots fail at sign-in.

The shots depend on the specific records named in `tests/manual/actors.ts`, so they cannot be
taken from a freshly seeded (`--seed`) database, which has no requests. Take them from a copy of
the demo dataset instead, and remove from that copy anything left over from development that a
reader would find confusing — for example an experimental role with its test user — before
capturing. Never capture against `data/fervid.db` itself.

## Checking your work

```
node tests/manual/build/build.mts --allow-unreferenced
npx tsc --noEmit
```

The build fails if you name a shot that does not exist, link to a page that does not exist,
or give a table a ragged row. Those failures are the point — they are what stops prose
describing a product that is not there.
