# Video 28: Notifications, search and history

Series: *Using DOSA day to day* (video 8 of 8) · Spec: `tests/tutorials/28-notifications-search-and-history.spec.ts`
Output: `output/tutorials/videos/28-notifications-search-and-history.*` · Target length: 4–5½ minutes

**Audience:** everyone who uses DOSA.

**Starting state** (off camera): `companyAfter(page, 8)` (videos 1–7; state.ts has no step 8), then
`afterVideo28Setup` in `state-28.ts`, all through the app's own screens:
1. Video 8's first request: Vikram raises the cement bill (₹1,85,000), Anita approves it, Meera pays it
   (NEFT). Anita then selects *Mark all read*, so those two notices are read.
2. Vikram raises *JCB hire for P-14 excavation* (Sahyadri Earthmovers, ₹48,000) for Anita and comments on it.
3. Anita raises *Binding wire for P-15 reinforcement* (Deccan, ₹36,500) and *Survey team lodging, Nashik*
   (Kulkarni, ₹21,000). Rajesh approves the wire and Meera pays it; Rajesh returns the lodging bill for correction.

Anita then has 6 notices, 4 unread (1 under Mentions, 0 under Reminders); badges Notifications 4, Approvals 1.

**Recording:** the Help videos page lists the videos in the folder `FERVID_TUTORIALS_DIR` names; the recording
server has none unless it is set. Record with
`FERVID_TUTORIALS_DIR=<worktree>/output/tutorials/help-preview-28 tests/tutorials/record.sh 28-notifications-search-and-history 4238`,
that folder holding copies of the finished videos 01–08 and 21–27 (.json, .mp4, .jpg, .vtt from each video's worktree).
Without it, the page shows *No setup videos yet*.

**Engine clash (worked around in the spec, scene 6 `before`):** overlay.ts styles its own cards with a global
`.tut-card` rule (position fixed, inset 0, opacity 0). The Help videos page uses the same class for its video cards,
so under the overlay they become invisible full-screen boxes that swallow clicks (Log out could not be clicked).
The spec adds `main .tut-card{position:static;…opacity:1…}` on that page only. A real fix belongs in overlay.ts
(rename its class, for example `tut-ovcard`).

**Ending state:** Anita's comment on the JCB request; that notice read; Anita signed out.

Facts checked in the running app (port 4238), as Anita (Requester + Manager):
- Sidebar: Home, **Notifications** (badge = unread), Requests → **All requests**, **Approvals** (badge 1),
  Budget → Variance grid, Reports, Help → **Help videos**, Coming soon. The bell is phone-only (✉ in the top bar).
- Notifications page: eyebrow *Your activity*, sub-line *4 unread of 6*, **Mark all read**, tabs **All 6 · Unread 4 ·
  Mentions 1 · Reminders 0**. Unread rows are shaded. A row opens its request and is marked read.
- Mentions holds notices waiting on your answer (returned, on hold, rejected, cancelled…); Reminders holds the
  scheduler's nudges (`store/inapp.go notificationKind`). Sunrise's rules: first reminder after 3 days, repeat every 2.
- A comment notifies nobody, except a requester answering a hold (`requests.go`, EventHoldAnswered).
- Request page: section **History and conversation**, *Everyone who can see this request sees this whole stream*,
  **Add a comment**, **Post comment**.
- All requests search placeholder: *Number, payee, requester, invoice, purpose…*; **Apply**; tabs Open · Needs me ·
  Closed · All. *Deccan* on Open: 0, Closed 2; All: requests 1 and 3.
- Phone (390 px): tabs **Home · Requests · Approve (centre) · Budget · More**; top bar ✉ with the unread count;
  More opens the full menu. Centre button by role: Approve, else Pay, else New (`nav.go centreActions`).
- No change-my-password screen for a non-admin. *Can't sign in?* (`/login/help`): *Send reset link* (sent only when
  reset email is configured) and **Contact your administrator** (Priya Sharma); the administrator resets it in Users.
- Email: notices stay in the app; email goes out only when the administrator has set up an allowed mail server.

---

## Title card
> Welcome to the last video in Using DOSA day to day.
> This one is for everyone: how to stay on top of your work, and find things fast.
> We follow Anita Desai, project manager on Pune Metro, after a few busy days.

## Step 1: Signing in, and the badges
*Sign-in page.* > Anita opens DOSA in her browser, and signs in with her email and password.
*Type, Login → Home. Ring the Needs my action tile.*
> Her home screen starts with what is waiting on her. Needs my action: two.
*Ring the Notifications badge.*
> On the menu, small numbers called badges count what is waiting. Notifications shows four unread notices.
*Ring the Approvals badge.*
> Approvals shows one request waiting for her decision. When nothing is waiting, the badge goes away.

## Step 2: The Notifications page
*Click Notifications. Ring the unread rows.*
> Notifications is your in-box inside DOSA. When something happens to a request you raised, or approve, a notice lands here.
> New notices are shaded until you open them.
*Ring the first two rows.*
> Her binding wire bill has been paid. And Rajesh returned another request for correction.
*Ring the tabs.*
> The tabs filter the list. Unread shows only what is new.
*Click Mentions.*
> Mentions holds notices that need an answer from you, like a request returned for correction.
*Ring Reminders.*
> Reminders is where DOSA nudges you. At Sunrise Infra, a request that waits on you for three days brings a reminder, and another every two days.
*Click All; ring Mark all read.*
> Mark all read clears the shading in one go.
> For now, DOSA keeps these notices in the app. It sends no emails unless your administrator has switched email on. So look here every day.
*Ring the JCB notice.* > The JCB hire bill needs her approval. She selects the notice.
*Click it → the request.* > Opening a notice marks it read, and takes you straight to the request.

## Step 3: A request's history and comments
*Scroll to History and conversation; ring it.*
> At the bottom of every request is its history and conversation.
> It lists every step, who took it, and when. Everyone who can see the request sees the whole story.
*Ring Vikram's comment.* > Vikram has left a comment: diesel is extra. Anita replies with a comment of her own.
*Type “Thanks, Vikram. Please send the diesel bill as a separate request.”, Post comment; ring it.*
> Her comment joins the history, with her name and the time.
> A comment does not send anyone a notice. If it is urgent, tell the person too.

## Step 4: Finding a request
*All requests.* > To find any request, open All requests.
*Ring Search.* > The search box takes a request number, a vendor, a person, an invoice number, or any word from the purpose.
*Type Deccan, Apply. Ring the tabs.* > Anita types Deccan. Nothing is open for that vendor, but Closed counts two.
*Click All.* > All shows every request, open or closed: here, the two paid Deccan bills.
*Ring Clear filters.* > Clear filters takes you back to the full list.

## Step 5: DOSA on your phone
*Panel: three real phone screenshots (Home, the More menu, Notifications).*
> DOSA works on your phone too. Open the same address in your phone's browser, and sign in.
*Light the Home phone.*
> Along the bottom are tabs: Home and Requests on the left. The big round button in the middle is your main job: Approve, for a manager like Anita.
> For accounts it is Pay, and for someone who only raises requests, New.
> The envelope at the top shows your unread notices.
*Light the More phone.* > More, at the bottom right, opens the full menu, with the same badges.
*Light Notifications.* > And the Notifications page works just as it does on a computer.

## Step 6: Help videos and your password
*Help videos page; ring the menu entry.*
> These videos live under Help, in Help videos.
*Ring the Using DOSA day to day cards.*
> There are two series: Using DOSA day to day, which you are watching now, and Setting up DOSA for a new company.
> Choose a video to watch it right here.
> Last, your password. Keep it to yourself, and never send it to anyone, not even to your administrator.
*Scroll the menu; Log out; Can't sign in?* > To change it, or if you forget it, select Can't sign in on the sign-in page.
*Ring Contact your administrator.*
> Your administrator sets a new password for you on the Users screen, and gives it to you privately.
> When email is switched on, DOSA can also send you a reset link.

## Recap
- Read the menu badges and the Notifications page
- Used Unread, Mentions and Reminders, and opened a notice
- Read a request's history, and added a comment
- Searched all requests, open and closed
- Saw DOSA on a phone, the Help videos, and how to get a new password

> You saw where your work waits for you, how to follow a request's story, and how to find any request in seconds.
> That completes Using DOSA day to day. Thank you for watching.
