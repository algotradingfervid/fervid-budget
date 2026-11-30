# Video 29 — Fixing a sent-back request

Series: *Using DOSA day to day* (shown as Video 9 of 16) · Spec: `tests/tutorials/29-fixing-a-sent-back-request.spec.ts`
Output: `output/tutorials/videos/29-fixing-a-sent-back-request.*` · Target length: 4–5 minutes · Port 4239

Audience: anyone who raises requests.

**Starting state** (`companyAfter(page, 8)` then `afterState29` in `state-29.ts`): the story company as the
setup series left it. Off camera, through the app's own screens:
- Priya turns on *Accounts review before payment* (Configuration).
- Vikram Singh (approver Anita Desai) raises three vendor invoice payments on Pune Metro Package 4, each with a
  PDF attached (the company rules require one):
  1. *Binding wire for pier P-18*, Cement and steel, Deccan Cement and Steel Traders, ₹36,000 (SIP-…-00001);
  2. *Crane hire for P-19 girder lift*, Equipment hire, Sahyadri Earthmovers, ₹1,20,000 (SIP-…-00002);
  3. *Scaffolding hire for pier P-17*, Equipment hire, Sahyadri, ₹45,000, with *Sahyadri quotation
     SE-26-0431.pdf* attached (SIP-…-00003).
- Anita approves 1 (it goes to Accounts review), rejects 2 (*The client has put the P-19 girder lift on hold. We
  will not hire the crane this month.*), and returns 3 (*This is the quotation. Please attach the final invoice.
  The invoice is for ₹48,000.*).
- Suresh Menon (Accounts Manager) sends 1 back from Accounts review (*The invoice has no GST number on it. Please
  get a corrected invoice from Deccan.*).

**Ending state:** 3 resubmitted at ₹48,000 with the invoice added (awaiting Anita); 1 awaiting Anita again; 2
rejected, re-raised once as SIP-…-00004 (awaiting Anita). No later video depends on it.

## Facts checked in the running app (port 4239, 1 Dec 2026) and the code

- Vikram (Requester) sees the menu *Home*, *Notifications* (with an unread count), *My requests*, *Help videos*.
  Home tiles: *Needs my action* (→ `/requests?bucket=needs-me`) and *My open requests*; areas *Needs your action*
  and *In progress*; card pills *Returned for correction* → *Waiting on you*.
- Notifications are in-app (email is off). Vikram's four: *SIP-…-00001 was sent back from Accounts review*
  (body: *The Accounts Manager sent … back to Anita Desai with a comment. It is waiting on Anita Desai again.*),
  *SIP-…-00003 was returned for correction*, *SIP-…-00002 was rejected* (*… This is final.*), *SIP-…-00001
  approved*. Newest first; a row opens the request (`/notifications/N/open`).
- A returned request opens on the correction screen (`request_returned`): banner *Anita Desai sent this back*
  with the reason in quotes; hint *Returned is not rejected. This request keeps its number and its history —
  correct it and send it again.*; fieldset *Correct and resubmit* (Short title, Invoice number, Invoice date,
  Amount with the amount in words, Purpose, Documents with *Attach the corrected document*); action bar note
  *Saving keeps it with you; resubmitting sends it back to Anita Desai.*; buttons **Edit every field**, **Save
  corrections**, **Resubmit for approval**; the comment box *Add a comment* in the history.
- Resubmitting adds the new file beside the old one (both listed under Attachments; there is no route that
  deletes a request attachment). Status → *Awaiting approval*, *Waiting on Anita Desai*; the history shows
  *Vikram Singh edited request …* with *Amount ₹45,000.00 → ₹48,000.00*, and *resubmitted*.
- Accounts review *Send back* (`AccountsSendBack`, `internal/store/accounts_review.go`) returns the request to
  **pending with its approver**, not to the requester; the sheet says *It goes back to Awaiting approval with
  Anita Desai, and Vikram Singh is told.* The requester's page has no banner for it; the comment is in the
  history as *Suresh Menon sent it back to Anita Desai: …*. A pending request still shows **Edit request** to
  its requester (the full form has an attachment field).
- Rejected: status *Rejected — final*, *Closed. Raise a new request if needed*; red banner *Anita Desai rejected
  this* with the reason. Listed under My requests → *Closed* (*Closed includes completed, rejected, withdrawn and
  cancelled requests.*). Reject sheet (approver side): *Rejection is final and read-only.*
- **Raise it again** (`ReraiseRequest`, `internal/store/request_transitions.go`): only for the requester, only
  a rejected request, only once (afterwards the button is **View re-raised request**). The copy gets a new
  number, status pending, the same approver while they can still approve; it copies every stored field (title,
  project, head, vendor, amount, invoice number and date, purpose, urgency, splits, the duplicate override
  reason) and **all attachments**. Its history starts with *Vikram Singh re-raised SIP-…-00002 as SIP-…-00004*;
  the rejection reason and old conversation stay on the old request. It goes straight to *Submitted. Anita Desai
  has been notified.* — *You can still edit this request until they act on it.*

---

## Title card (narrated)

Bullets: Find out when a request comes back to you, and read the reason · Correct a returned request and send it
again · Know the difference between returned and rejected, and raise a rejected request again

> Welcome to Using DOSA day to day.
> This video is for everyone who raises requests.
> Sometimes a request comes back to you. You will see where you find out, how to fix it and send it again, and what to do when a request is rejected.

## Step 1 — Where you find out

> Vikram Singh is a site engineer on the Pune Metro project. He raises requests, and Anita Desai approves them. He signs in with his email and password.

*Sign in; ring the Needs my action tile (1) and the Returned for correction pill.*
> On his home screen, Needs my action shows one request waiting on him. Below it, the request is marked Returned for correction, and Waiting on you.

*Ring Notifications in the menu (4).*
> The number next to Notifications counts his unread messages. DOSA tells you here whenever something happens to your request.

*Open Notifications; ring the three rows.*
> Notifications lists what happened, newest first. One request was returned for correction, one was rejected, and one was sent back from Accounts review.

## Step 2 — Reading the reason

*Click the returned notification; ring the banner.*
> A notification opens the request it is about. At the top is Anita Desai's reason, in her own words. The file he attached is the quotation. She needs the final invoice, which is for ₹48,000.

*Ring the hint.*
> Returned is not rejected. The request keeps its number and its history. He only has to correct it and send it again.

*Scroll to the comment box; ring it.*
> If the reason is not clear, he can ask Anita Desai in the comment box at the bottom, instead of guessing.

## Step 3 — Correcting it and sending it again

*Ring the Correct and resubmit fields.*
> The fields that most often need a fix are right here: the title, the invoice, the amount and the purpose.

*Type 48000 in Amount; ring it.*
> He changes the amount to ₹48,000. The amount in words changes with it, so he can check it.

*Attach Sahyadri invoice SE-26-0431.pdf; ring the uploader.*
> Next, under Attach the corrected document, he adds the invoice. The quotation stays on the request too, next to the invoice.

*Ring Edit every field.*
> To change anything else, such as the project, the head or the vendor, Edit every field opens the full form.

*Ring Save corrections and Resubmit for approval.*
> Save corrections keeps it with him, to finish later. Resubmit for approval sends it back to Anita Desai.

*Resubmit; ring the request head.*
> It is back with Anita Desai, Awaiting approval, for ₹48,000. Its history shows exactly what he changed.

## Step 4 — Sent back from Accounts review

> Next, the message from Accounts review.

*Notifications → the sent-back row; ring the request head.*
> Before anything is paid, Suresh Menon, the Accounts Manager, checks each approved request. He sent this one back. See where it went: back to Anita Desai, Awaiting approval. Accounts sends a request back to the approver, not to you.

*Ring Suresh's entry in the history.*
> His comment is in the history: the invoice has no GST number, so Deccan must send a corrected one.

*Ring Edit request.*
> While it is awaiting approval, Vikram Singh can still change it. When the corrected invoice arrives, he attaches it with Edit request, and Anita Desai approves it again.

## Step 5 — Rejected, and raising it again

*My requests → Closed; ring the crane request.*
> The third request was rejected. Under My requests, the Closed tab keeps it.

*Open it; ring the status and the red banner.*
> Rejected is different. It is final: the request is closed, and can no longer be changed or paid. Anita Desai's reason: the client has put the girder lift on hold.
> So, returned means fix it and send it again. Rejected means this request is closed for good.

*Ring Raise it again.*
> A week later, the client restarts the work. He does not have to type it all again. Raise it again makes a new request from the rejected one.

*Click it; ring the new number and the Submitted banner.*
> It gets a new number, and goes straight to Anita Desai for approval.

*View this request; ring the attachment.*
> The copy keeps every detail, and the invoice he attached.

*Ring the first history line (re-raised … as …).*
> Its history starts fresh, and says which request it came from. The old one stays rejected, with its reason. If a detail has changed, such as the invoice date, Edit request lets him correct it until she decides.

*My requests → Closed → the old request; ring View re-raised request.*
> A rejected request can be raised again only once. After that, it links to its copy.

## Closing card (narrated)

> In this video, you fixed a returned request and sent it again, and raised a rejected one again.
> When a request comes back, read the reason first, and fix exactly what was asked.

Next: video 30, *Accepting a shortfall* (shown on the card as Video 10).
