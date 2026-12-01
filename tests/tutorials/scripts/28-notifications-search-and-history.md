# Video 28: Notifications, search and history

Series: *Using DOSA day to day* (video 8 of 16; next: 29 Fixing a sent-back request) · Spec: `tests/tutorials/28-notifications-search-and-history.spec.ts`
Output: `output/tutorials/videos/28-notifications-search-and-history.*` · Target length: 4–5½ minutes

**Audience:** everyone who uses DOSA.

**Starting state** (off camera): `companyAfter(page, 8)` (videos 1–7; state.ts has no step 8), then
`afterVideo28Setup` in `state-28.ts`, all through the app's own screens:
1. Video 8's first request: Vikram raises the cement bill (₹1,85,000), Anita approves it, Meera pays it
   (NEFT). Anita then selects *Mark all read*, so those two notices are read.
2. Vikram raises *JCB hire for P-14 excavation* (Sahyadri Earthmovers, ₹48,000) for Anita and comments on it.
   The comment sends Anita a *New comment on …* notice; she opens it off camera, so it is read.
3. Anita raises *Binding wire for P-15 reinforcement* (Deccan, ₹36,500) and *Survey team lodging, Nashik*
   (Kulkarni, ₹21,000). Rajesh approves the wire and Meera pays it; Rajesh returns the lodging bill for correction.

Anita then has 7 notices, 4 unread (1 under Mentions, 0 under Reminders); badges Notifications 4, Needs my action 2, Approvals 1.

**Recording:** the Help videos page lists the videos in the folder `FERVID_TUTORIALS_DIR` names; the recording
server has none unless it is set. Record with
`TUT_CURTAIN_HOLD=1.8 FERVID_TUTORIALS_DIR=<main checkout>/.work/phone-preview/tutorials tests/tutorials/record.sh 28-notifications-search-and-history 21104`,
that folder holding the finished videos (finished videos with .json, .mp4, .jpg, .vtt).
Without it, the page shows no videos.

**Ending state:** Anita's comment on the JCB request (Vikram gets a notice); that notice read; password unchanged; Anita signed out.

Facts re-checked 2026-12-02 in the running app (port 21104, vid2/base2), as Anita (Requester + Manager):
- Sidebar: Home, **Notifications** (badge = unread), Requests → **All requests**, **Approvals** (badge 1),
  Budget → Variance grid, Reports, Help → **Help videos** (tabs Day to day · Setup; Who is it for chips; Search titles; player at `?v=NN`), Coming soon, then **Change password** and Log out under the user block. The bell is phone-only (✉ in the top bar).
- Notifications page: eyebrow *Your activity*, sub-line *4 unread of 7*, **Mark all read**, tabs **All 7 · Unread 4 ·
  Mentions 1 · Reminders 0**. Unread rows are shaded. No web addresses: each row ends with an **Open request →** button.
  A row opens its request and is marked read. One action gives each person at most one notice.
- Mentions holds notices waiting on your answer (returned, on hold, rejected, cancelled…); Reminders holds the
  scheduler's nudges (`store/inapp.go notificationKind`). Sunrise's rules: first reminder after 3 days, repeat every 2.
- A comment notifies the requester, the approver and the accountant holding the request, never its author
  (`store/migrations_reqflow.go`, request_comment). Anita's comment on the JCB bill notifies Vikram.
- History shows field changes as *Field old → new* (`request_detail.html` `.Changes`; vendor, project, head by name).
- Request page: section **History and conversation**, *Everyone who can see this request sees this whole stream*,
  **Add a comment**, **Post comment**.
- All requests search placeholder: *Number, payee, requester, invoice, purpose…*; **Apply**; tabs Open · Needs me ·
  Closed · All. *Deccan* on Open: 0, Closed 2; All: requests 1 and 3.
- Search matches the invoice number as typed (substring): `SE/2026/0412` and `0412` find the JCB bill, but
  `SE-2026-0412` and `SE20260412` find nothing. Only the duplicate check ignores punctuation (`InvoiceKey`).
  So the narration says "as it is on the bill, or just its last few digits".
- Phone (390 px): tabs **Home · Requests · Approve (centre) · Budget · More**; top bar ✉ with the unread count;
  More opens the full menu. Centre button by role: Approve, else Pay, else New (`nav.go centreActions`).
- **Change password** (`/account/password`) for every signed-in user: Current password, New password, Confirm new
  password; *at least 12 characters, including a letter and a number*. Not submitted on camera.
- *Can't sign in?* (`/login/help`) with email off: *Email password reset is not enabled for this installation. Your
  administrator can restore access without email.* and **Contact your administrator** (Priya Sharma); the
  administrator resets it in Users.
- Email stays off: notices stay in the app.

---

## Title card
> Welcome back to Using DOSA day to day.
> This one is for everyone: how to stay on top of your work, and find things fast.
> We follow Anita Desai, project manager on Pune Metro, after a few busy days.

## Step 1: Signing in, and the badges
*Sign-in page.* > Anita opens DOSA in her browser, and signs in with her email and password.
*Type, Login → Home. Ring the Needs my action tile.*
> Her home screen starts with what is waiting on her. Needs my action: two.
*Ring the Notifications badge.*
> On the menu, small numbers called badges count what is waiting. Notifications shows four unread notices.
*Ring the Approvals badge.*
> Approvals shows one request waiting for her decision.

## Step 2: The Notifications page
*Click Notifications. Ring the unread rows.*
> Notifications is your in-box inside DOSA. When something happens to a request you raised, or approve, a notice lands here.
> New notices are shaded until you open them.
*Ring the first two rows.*
> Her binding wire bill has been paid. And Rajesh returned another request for correction.
*Ring the tabs.*
> The tabs filter the list.
*Click Mentions.*
> Mentions holds notices that need an answer from you, like a request returned for correction.
*Ring Reminders.*
> Reminders holds DOSA’s nudges. At Sunrise Infra, a request waiting on you for three days brings one, and another every two days.
*Click All; ring Mark all read.*
> Mark all read clears the shading in one go.
> For now, DOSA sends no emails, so look here every day.
*Ring the JCB notice.* > The JCB hire bill needs her approval. Every notice ends with Open request, and she selects it.
*Click Open request → the request.* > Opening a notice marks it read, and takes you straight to the request.

## Step 3: A request's history and comments
*Scroll to History and conversation; ring it.*
> At the bottom of every request is its history and conversation.
> It lists every step, who took it, and when.
> If someone changes a detail, like the vendor or the head, it shows the old value and the new one.
*Ring Vikram's comment.* > Vikram has left a comment: diesel is extra. Anita replies with a comment of her own.
*Type “Thanks, Vikram. Please send the diesel bill as a separate request.”, Post comment; ring it.*
> Her comment joins the history, with her name and the time.
> Vikram gets a notice about it, and so would the approver and the accountant handling it.

## Step 4: Finding a request
*All requests.* > To find any request, open All requests.
*Ring Search.* > The search box takes a request number, a vendor, a person, or any word from the purpose.
> For an invoice number, type it as it is on the bill, or just its last few digits.
*Type Deccan, Apply. Ring the tabs.* > Anita types Deccan. Nothing is open for that vendor, but Closed counts two.
*Click All.* > All shows every request, open or closed: here, the two paid Deccan bills.

## Step 5: DOSA on your phone
*Panel: three real phone screenshots (Home, the More menu, Notifications).*
> DOSA works on your phone too, in its browser.
*Light the Home phone.*
> Along the bottom are tabs: Home and Requests on the left. The big round button in the middle is your main job: Approve, for a manager like Anita.
> The envelope at the top shows your unread notices.
*Light the More phone.* > More, at the bottom right, opens the full menu, with the same badges.

## Step 6: Help videos and your password
*Help videos page (Day to day tab open); ring the menu entry.*
> These videos live under Help, in Help videos.
*Ring the tabs (Day to day 16 · Setup 8).*
> Day to day is for everyday work. Setup is for a new company.
*Ring "Who is it for" (All · Requesters · Approvers · Accounts · Finance & admins).*
> Who is it for narrows the list to your job. Anita selects Approvers.
*Click Approvers; ring the list.*
> Now the list shows only videos for approvers. She selects one.
*Click "Approving requests" → player view (`?v=22`); ring the player.*
> The video plays on this page, with Previous and Next below it.
> Last, your password, which is yours alone.
*Scroll the menu; ring Change password.* > To change it, select Change password, at the bottom of the menu.
*Click it; ring the form.*
> Type your current password, then the new one twice: twelve characters or more, with a letter and a number.
*Log out; ring Can't sign in?* > If you forget it, select Can’t sign in on the sign-in page.
*Click it; ring Contact your administrator.*
> Reset by email is off here, so ask your administrator. They set a new password on the Users screen, and give it to you privately.

## Recap
- Read the menu badges and the Notifications page
- Used Unread, Mentions and Reminders, and opened a notice
- Read a request's history, and added a comment
- Searched all requests, open and closed
- Saw DOSA on a phone, the Help videos, and how to change your password

> You saw where your work waits for you, how to follow a request's story, and how to find any request in seconds.
> Next, fixing a request that was sent back to you. See you there.

Next: Video 9 — Fixing a sent-back request (file 29).
