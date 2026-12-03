// This file is the notification service itself: for one event on one request
// it works out who should be told, writes their in-app notifications, and
// queues the email when the admin has switched email on for that event (the
// mail worker in outbox.go sends it). It also renders the admin-editable
// {{token}} templates used for both.

package notify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"fervidbudget/internal/money"
	"fervidbudget/internal/store"
)

// Service sends workflow notifications. The application builds one at
// start-up and shares it with the reminder job and the mail worker, so all
// email goes through the same outbox and mailer.
type Service struct {
	st     *store.Store
	mailer Mailer
	// wake tells the mail worker an email was queued, so it is sent now
	// rather than on the worker's next tick.
	wake chan struct{}
	// linkBase is the operator's site address (FERVID_BASE_URL), which
	// request links use ahead of the saved base URL (SetLinkBase).
	linkBase string
}

// NewService builds a Service that reads rules and people from st, queues
// email in st's outbox, and sends it through mailer (see MailWorker).
func NewService(st *store.Store, mailer Mailer) *Service {
	return &Service{st: st, mailer: mailer, wake: make(chan struct{}, 1)}
}

// SetLinkBase makes request links in emails start with base, the operator's
// FERVID_BASE_URL, whatever base URL is saved on the rules screen, as reset
// links do (ruling R4-7). With base "" they use the saved one. The application
// calls it once, before the mail worker starts.
func (s *Service) SetLinkBase(base string) {
	s.linkBase = base
}

// mailSetUp reports whether s's mailer sends with the saved settings app
// (Mailer.SetUp, MailSetUp for the real one).
func (s *Service) mailSetUp(app store.MailSettings) bool {
	return s.mailer.SetUp(app)
}

// RequestView is the flattened request an email template renders from. It
// carries display strings, not store types, so a template can never reach into
// the model; templateFields decides which of these a template may use.
type RequestView struct {
	Number, Treatment, Type, Project, Head, Payee, Purpose, Status string
	Amount, ApprovedAmount                                         int64
	NeededBy                                                       string
	RequesterName, RequesterEmail                                  string
	ManagerName, ManagerEmail                                      string
	SubmittedOn, ProcessingOn                                      string
	// PaidAmount and PaidOn describe the payment linked to the request, and
	// are zero until one exists. They are what the settlement events mean by
	// "paid": Amount is what was asked for, ApprovedAmount what was signed
	// off, and neither is what left the bank.
	PaidAmount int64
	PaidOn     string
	// BankAmount is the part of PaidAmount transferred to the bank, and
	// Deductions what was withheld from it, per kind (R2-16).
	BankAmount int64
	Deductions []store.Deduction
	// ReversedAmount is the amount of the request's most recently reversed
	// payment (store.ReversePayment), zero when none was.
	ReversedAmount int64
	Link           string
	// HolderEmail is the accountant holding the reservation (processing_by),
	// empty when nobody holds it or the holder may not see the request. It is
	// routing data, not a template token: the events routesToHolder names are
	// emailed to this one address instead of the whole Accounts group.
	HolderEmail string
	// OnHold is the request's on-hold flag, for the {{status}} token.
	OnHold bool
	// VerbalPayable is store.Request.VerbalPayable, for the
	// {{after_reversal}} token.
	VerbalPayable bool
	// HolderName is who holds the reservation now (Request.ProcessingByName),
	// the {{holder}} token; empty when nobody does.
	HolderName string
	// ActorName is who did what the notice reports (WithActor), the {{actor}}
	// token: an administrator rejecting a returned request is not its
	// approver (N2). Without one, for instance in a reminder, it is the
	// approver.
	ActorName string
}

// actorKey carries the name of the person whose action is being notified.
type actorKey struct{}

// WithActor returns ctx naming actor as the person whose action the notices
// sent with it report ({{actor}}). The application sets it from the signed-in
// user for every action it notifies.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// Notify writes the in-app rows first — they always fire — and then, only if
// the event's email channel is switched on, resolves email recipients and
// queues the email. It never waits on the mail server: the mail worker sends
// the email later, retrying if it fails (ruling R1-2).
func (s *Service) Notify(ctx context.Context, event string, req store.Request) error {
	_, _, err := s.notify(ctx, event, req)
	return err
}

// NotifyExcept is Notify that does not tell the user except about their own
// action: they get no in-app row, and as the requester, the approver or one
// of the Accounts group their address is left off the email (the rule's own
// address lists are kept as typed). Blanking the holder's address would send
// a holder-routed email to the whole group instead, so it is not; no rule
// that routes to the holder is sent this way.
func (s *Service) NotifyExcept(ctx context.Context, event string, req store.Request, except int64) error {
	_, _, err := s.notifyExcept(ctx, event, req, except)
	return err
}

// NotifyAction sends the notices of one action on req: events in order, the
// most specific first. A person told by an earlier event is not told by a
// later one, in the app or by email, so one action reaches each person at most
// once (fix round 2): the accountant holding a request on hold hears its
// requester's answer as "hold answered", not as a comment as well. except is
// left out of every event, as in NotifyExcept. A failed event does not stop
// the later ones; the errors are returned together.
func (s *Service) NotifyAction(ctx context.Context, req store.Request, except int64, events ...string) error {
	once := &toldOnce{users: map[int64]bool{}, addrs: map[string]bool{}}
	var errs []error
	for _, event := range events {
		_, msg, err := s.deliverOnce(ctx, event, req, except, once)
		if err == nil && msg != nil {
			err = s.enqueue(ctx, event, req, msg.Message)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", event, err))
		}
	}
	return errors.Join(errs...)
}

// toldOnce is who one action has told so far (NotifyAction): user ids for
// the in-app notices and lower-cased addresses for the emails.
type toldOnce struct {
	users map[int64]bool
	addrs map[string]bool
}

// notify is Notify that also returns the names of the people who got an
// in-app notification, and whether an email was queued. The reminder job
// records both on the request's history; taking them from the delivery
// itself, rather than resolving the recipients a second time, keeps the
// history and the delivery in step.
//
// Everyone is checked against the request's visibility rules first: Accounts
// users who may not see the request are dropped, and the requester's,
// approver's or holder's email address is blanked if that person may not see
// it. An unknown event (no rule row) is silently ignored.
func (s *Service) notify(ctx context.Context, event string, req store.Request) (told []string, emailed bool, err error) {
	return s.notifyExcept(ctx, event, req, 0)
}

// notifyExcept is notify leaving out the user except (see NotifyExcept); 0
// leaves out nobody.
func (s *Service) notifyExcept(ctx context.Context, event string, req store.Request, except int64) (told []string, emailed bool, err error) {
	told, msg, err := s.deliver(ctx, event, req, except)
	if err != nil || msg == nil {
		return told, false, err
	}
	if err := s.enqueue(ctx, event, req, msg.Message); err != nil {
		return told, false, err
	}
	return told, true, nil
}

// preparedMail is an email deliver rendered but did not queue, with the link
// to its request.
type preparedMail struct {
	Message
	Link string
}

// deliver writes the in-app rows for event on req and returns who got one,
// and the email to queue (nil when there is none). notifyExcept queues it at
// once; the reminder job gathers a pass's emails into digests first.
func (s *Service) deliver(ctx context.Context, event string, req store.Request, except int64) (told []string, msg *preparedMail, err error) {
	return s.deliverOnce(ctx, event, req, except, nil)
}

// deliverOnce is deliver leaving out everyone once has already told, and
// adding those it tells; a nil once leaves out nobody.
func (s *Service) deliverOnce(ctx context.Context, event string, req store.Request, except int64, once *toldOnce) (told []string, msg *preparedMail, err error) {
	cfg, err := s.st.NotificationSetting(ctx, event)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil // unknown event: nothing configured, nothing to deliver
	}
	if err != nil {
		return nil, nil, err
	}
	app, err := s.st.GetMailSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	view, err := s.newRequestView(ctx, req, app)
	if err != nil {
		return nil, nil, err
	}
	accountUsers, err := s.accountsUsers(ctx, event, cfg, req)
	if err != nil {
		return nil, nil, err
	}
	accountUsers = s.visibleTo(ctx, accountUsers, req)
	copies, err := s.accountsManagerCopies(ctx, event, cfg, req)
	if err != nil {
		return nil, nil, err
	}
	if len(copies) == 0 {
		if copies, err = s.reminderStandIns(ctx, event, cfg, req); err != nil {
			return nil, nil, err
		}
	}
	if except != 0 {
		isExcept := func(u store.User) bool { return u.ID == except }
		accountUsers = slices.DeleteFunc(accountUsers, isExcept)
		copies = slices.DeleteFunc(copies, isExcept)
	}
	if req.RequesterID == except || !s.st.UserCanViewRequest(ctx, req.RequesterID, req) {
		view.RequesterEmail = ""
	}
	if req.ManagerID == except || !s.st.UserCanViewRequest(ctx, req.ManagerID, req) {
		view.ManagerEmail = ""
	}

	if req.ProcessingBy != nil && !s.st.UserCanViewRequest(ctx, *req.ProcessingBy, req) {
		view.HolderEmail = ""
	}
	// 1. In-app, always.
	told, err = s.writeInApp(ctx, event, cfg, req, view, accountUsers, copies, except, once)
	if err != nil {
		return told, nil, err
	}

	// 2. Email, only when this event opted in and mail is set up.
	if !cfg.EmailEnabled || !s.mailSetUp(app) {
		return told, nil, nil
	}
	to, cc := resolveRecipients(event, cfg, app, view, emails(accountUsers))
	if len(copies) > 0 {
		to = append(to, dedupe(slices.Concat(to, cc), emails(copies))...)
	}
	if once != nil {
		told := func(e string) bool { return once.addrs[e] }
		to, cc = slices.DeleteFunc(to, told), slices.DeleteFunc(cc, told)
		for _, e := range slices.Concat(to, cc) {
			once.addrs[e] = true
		}
	}
	if len(to) == 0 && len(cc) == 0 {
		return told, nil, nil
	}
	subject, err := renderTemplate(cfg.SubjectTemplate, view)
	if err != nil {
		return told, nil, fmt.Errorf("notification %q subject: %w", event, err)
	}
	if urgentForHolder(event, req) && view.HolderEmail != "" && slices.Contains(to, strings.ToLower(view.HolderEmail)) {
		subject = urgentPrefix + subject
	}
	body, err := renderTemplate(cfg.BodyTemplate, view)
	if err != nil {
		return told, nil, fmt.Errorf("notification %q body: %w", event, err)
	}
	return told, &preparedMail{Message{From: FromHeader(app), To: to, Cc: cc, Subject: subject, Body: body}, view.Link}, nil
}

// accountsUsers loads the Accounts group when the rule includes Accounts, and
// nobody otherwise. The group is everyone who can process payments, except:
//   - accounts_review_needed and reminder_accounts_review, and request_urgent
//     on a request in Accounts review: the Accounts Managers, the people who
//     can review (accounts_review:approve);
//   - request_assigned and request_comment: nobody, so the holder (routesToHolder)
//     is the only Accounts recipient and an unassigned request never falls
//     back to the whole group;
//   - request_urgent on a request an Accounts Manager has just taken on its
//     verbal approval and assigned: nobody. The assignee hears it through
//     their own request_assigned, marked urgent (urgentForHolder), and the
//     email still copies management, once, as the approval would;
//   - request_verbal_approval: those who may pay it now (ruling R3-16,
//     store.VerbalPayers);
//   - request_withdrawn_verbal and verbal_approval_lapsed: those it told
//     who may pay on a verbal approval (store.VerbalNoticeHolders).
//   - request_hold_answered: those who may lift the hold (store.HoldLifters).
func (s *Service) accountsUsers(ctx context.Context, event string, cfg store.NotificationSetting, req store.Request) ([]store.User, error) {
	if !cfg.IncludeAccounts {
		return nil, nil
	}
	switch {
	case event == EventAccountsReviewNeeded, event == EventReminderAccountsReview, event == EventAccountsReviewBalance,
		event == EventRequestUrgent && req.Status == "accounts_review":
		return s.st.UsersWithPermission(ctx, "accounts_review", "approve")
	case event == EventRequestAssigned, event == EventPaymentReversedAccounts, event == EventRequestComment, event == EventReservationMovedAway,
		event == EventRequestUrgent && req.Status == "processing" && req.AssignedBy != nil:
		return nil, nil
	case event == EventRequestVerbalApproval:
		return s.st.VerbalPayers(ctx, req)
	case event == EventVerbalWithdrawn, event == EventVerbalLapsed:
		return s.st.VerbalNoticeHolders(ctx, req.ID)
	case event == EventVerbalDisputed:
		return s.disputeAudience(ctx)
	case event == EventAccountsReviewException:
		return s.usersWithAny(ctx, [][2]string{{"accounts_review", "approve"}, {"user", "edit"}})
	case event == EventHoldAnswered:
		return s.st.HoldLifters(ctx, req)
	}
	return s.st.UsersWithPermission(ctx, "payment", "process")
}

// disputeAudience is the Accounts side of verbal_approval_disputed: the
// Accounts group (payment:process), the Accounts Managers
// (accounts_review:approve) and the administrators (user:edit), each once.
func (s *Service) disputeAudience(ctx context.Context) ([]store.User, error) {
	return s.usersWithAny(ctx, [][2]string{{"payment", "process"}, {"accounts_review", "approve"}, {"user", "edit"}})
}

// usersWithAny is everyone who holds any of the grants, each once, in the
// grants' order.
func (s *Service) usersWithAny(ctx context.Context, grants [][2]string) ([]store.User, error) {
	var out []store.User
	seen := map[int64]bool{}
	for _, g := range grants {
		users, err := s.st.UsersWithPermission(ctx, g[0], g[1])
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			if !seen[u.ID] {
				seen[u.ID] = true
				out = append(out, u)
			}
		}
	}
	return out, nil
}

// accountsManagerCopies are the people copied, on top of the rule's audience,
// on the stale reminder for a request an Accounts Manager assigned: the
// Accounts Managers, who reassign it when the assignee is away. It is nobody
// for every other event, for a self-reserved request, for a request on hold
// (it waits on the requester, so there is nothing to reassign; R4-13), and
// when the rule leaves Accounts out. Only those who may see the request are
// returned.
func (s *Service) accountsManagerCopies(ctx context.Context, event string, cfg store.NotificationSetting, req store.Request) ([]store.User, error) {
	if event != EventReminderStaleReservation || !cfg.IncludeAccounts || req.AssignedBy == nil || req.OnHold {
		return nil, nil
	}
	ams, err := s.st.UsersWithPermission(ctx, "accounts_review", "approve")
	if err != nil {
		return nil, err
	}
	return s.visibleTo(ctx, ams, req), nil
}

// reminderStandIns are the people a reminder goes to in place of the one it is
// for, when that person may no longer see the request — deactivated, or their
// grant or scope taken away (ruling R1-3): the other active approvers for a
// pending-approval or record-approval reminder, the other active accountants (payment:process)
// for a stale reservation. Only those who may see the request are returned,
// and never the requester, who cannot decide their own request. It is nobody
// for every other event and whenever the person the reminder is for can still
// act on it.
func (s *Service) reminderStandIns(ctx context.Context, event string, cfg store.NotificationSetting, req store.Request) ([]store.User, error) {
	var users []store.User
	var err error
	switch {
	case (event == EventReminderPending || event == EventReminderApprovalToRecord) && cfg.IncludeManager && req.ManagerID != 0 &&
		!s.st.UserCanViewRequest(ctx, req.ManagerID, req):
		users, err = s.st.ListApprovers(ctx, req.RequesterID)
	case event == EventReminderStaleReservation && cfg.IncludeAccounts && req.ProcessingBy != nil &&
		!s.st.UserCanViewRequest(ctx, *req.ProcessingBy, req):
		users, err = s.st.UsersWithPermission(ctx, "payment", "process")
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	users = slices.DeleteFunc(users, func(u store.User) bool { return u.ID == req.RequesterID })
	return s.visibleTo(ctx, users, req), nil
}

// visibleTo keeps the users who may see req.
func (s *Service) visibleTo(ctx context.Context, users []store.User, req store.Request) []store.User {
	var out []store.User
	for _, u := range users {
		if s.st.UserCanViewRequest(ctx, u.ID, req) {
			out = append(out, u)
		}
	}
	return out
}

// writeInApp creates one notifications row per resolved recipient who may see
// the request, then one per copied user (see accountsManagerCopies) not
// already told, and returns those recipients' names so the reminder job can
// record who it told. The title is the rendered subject when the template is
// valid and a plain fallback when it is not — a broken email template must
// never cost the user their in-app record.
//
// Kind is left empty: store.AddNotification derives it from the event, which is
// the one definition the notification centre's filter queries.
func (s *Service) writeInApp(ctx context.Context, event string, cfg store.NotificationSetting, req store.Request, v RequestView, accountUsers, copies []store.User, except int64, once *toldOnce) ([]string, error) {
	var accountIDs []int64
	names := map[int64]string{}
	for _, u := range accountUsers {
		accountIDs = append(accountIDs, u.ID)
		names[u.ID] = u.Name
	}
	recipients := resolveInAppUsers(event, cfg, req, accountIDs)
	for _, u := range copies {
		names[u.ID] = u.Name
		if !slices.Contains(recipients, u.ID) {
			recipients = append(recipients, u.ID)
		}
	}
	if req.RequesterID != 0 && v.RequesterName != "" {
		names[req.RequesterID] = v.RequesterName
	}
	if req.ManagerID != 0 && v.ManagerName != "" {
		names[req.ManagerID] = v.ManagerName
	}
	title, err := renderTemplate(cfg.SubjectTemplate, v)
	if err != nil || strings.TrimSpace(title) == "" {
		title = cfg.Label
		if title == "" {
			title = event
		}
		title += " · " + v.Number
	}
	body, err := renderInAppBody(cfg.BodyTemplate, v)
	if err != nil {
		body = ""
	}
	var reqID *int64
	if req.ID != 0 {
		id := req.ID
		reqID = &id
	}
	var told []string
	for _, uid := range recipients {
		if uid == except || (once != nil && once.users[uid]) || !s.st.UserCanViewRequest(ctx, uid, req) {
			continue
		}
		t := title
		if urgentForHolder(event, req) && uid == *req.ProcessingBy {
			t = urgentPrefix + title
		}
		if _, err := s.st.AddNotification(ctx, store.Notification{
			UserID: uid, Event: event, RequestID: reqID,
			Title: t, Body: body, Href: requestHref(req),
		}); err != nil {
			return told, err
		}
		if once != nil {
			once.users[uid] = true
		}
		name, ok := names[uid]
		if !ok {
			// The reservation holder addressed personally need not still hold
			// payment:process — a reservation outlives a role change — so their
			// name is not always in the group already loaded.
			//
			// A failure here costs a name in an audit summary, never a delivery:
			// the row above is already written, and returning an error would
			// abort the reminder batch before MarkReminderSent stamps the
			// cadence, which would re-send the same reminder on every tick.
			if u, uerr := s.st.UserByID(ctx, uid); uerr == nil {
				name = u.Name
				names[uid] = name
			}
		}
		if name != "" {
			told = append(told, name)
		}
	}
	return told, nil
}

// audience is which of a rule's recipient groups are told about one event on
// one request. Both channels (in-app and email) start from it, so they cannot
// disagree about who an event is for.
type audience struct {
	requester bool
	manager   bool // the request's approver
	// accounts means the Accounts side: the reservation holder for the events
	// routesToHolder names, otherwise the whole Accounts group.
	accounts bool
	// copyManagement adds the management addresses from the mail settings to
	// the email's Cc line. It has no in-app counterpart.
	copyManagement bool
}

// audienceFor applies a rule's include switches to one event. The only event
// with extra conditions is the urgent flag, which has two send points: while
// the request is still pending it is the approver's problem, and once it is
// past approval it is Accounts' (with management copied on the email) and no
// longer the approver's.
//
// An approval, or a balance kept payable, that went to Accounts review
// (status accounts_review, which only happens while accounts_review_enabled
// is on) is not the Accounts group's news yet: the Accounts Managers hear of it through accounts_review_needed,
// and the colleagues only when one of them is assigned it. Its urgency does
// reach Accounts: accountsUsers makes the Accounts side of request_urgent the
// Accounts Managers while the request is in review, and the assignee's own
// notice is marked urgent (urgentForHolder).
func audienceFor(event string, cfg store.NotificationSetting, status string) audience {
	urgentBeforeApproval := event == EventRequestUrgent && status == "pending"
	urgentAfterApproval := event == EventRequestUrgent && status != "pending"
	inReview := status == "accounts_review" && (event == EventRequestApproved || event == EventBalancePayable)
	return audience{
		requester:      cfg.IncludeRequester,
		manager:        cfg.IncludeManager && !urgentAfterApproval,
		accounts:       cfg.IncludeAccounts && !urgentBeforeApproval && !inReview,
		copyManagement: copiesManagement(event) && !urgentBeforeApproval,
	}
}

// copiesManagement reports whether event's email copies the management list
// whatever the rule's switches say: an approval, and an urgent request once it
// is past approval (audienceFor). The rules screen's "Goes to" says so
// (AudienceText).
func copiesManagement(event string) bool {
	return event == EventRequestApproved || event == EventRequestUrgent
}

// resolveInAppUsers lists the user ids that get an in-app notification, in
// order and without duplicates. For the events routesToHolder names, the
// Accounts side is the user holding the reservation whenever somebody holds
// it, even if that user turns out not to be allowed to see the request (they
// are then skipped, and the group is not told instead).
func resolveInAppUsers(event string, cfg store.NotificationSetting, req store.Request, accountIDs []int64) []int64 {
	who := audienceFor(event, cfg, req.Status)
	var ids []int64
	if who.requester && req.RequesterID != 0 {
		ids = append(ids, req.RequesterID)
	}
	if who.manager && req.ManagerID != 0 {
		ids = append(ids, req.ManagerID)
	}
	if who.accounts {
		if routesToHolder(event) && req.ProcessingBy != nil && *req.ProcessingBy != 0 {
			ids = append(ids, *req.ProcessingBy) // the person who reserved it
		} else {
			ids = append(ids, accountIDs...)
		}
	}
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// resolveRecipients works out the email To and Cc lists: the rule's extra
// addresses plus the requester's, approver's and Accounts' addresses its
// audience calls for, lower-cased and without duplicates (an address on To is
// not repeated on Cc). For the events routesToHolder names, Accounts means the
// holder's address when there is one; unlike the in-app side, a request whose
// holder has no usable address (none held, no email, or not allowed to see
// the request) falls back to the whole Accounts group.
func resolveRecipients(event string, cfg store.NotificationSetting, app store.MailSettings, v RequestView, accounts []string) (to, cc []string) {
	who := audienceFor(event, cfg, v.Status)
	toList, ccList := typedRecipients(event, cfg, app, v.Status)
	if who.requester {
		toList = append(toList, v.RequesterEmail)
	}
	if who.manager {
		toList = append(toList, v.ManagerEmail)
	}
	if who.accounts {
		if routesToHolder(event) && v.HolderEmail != "" {
			toList = append(toList, v.HolderEmail)
		} else {
			toList = append(toList, accounts...)
		}
	}
	to = dedupe(nil, toList)
	cc = dedupe(to, ccList)
	return to, cc
}

// typedRecipients are the addresses an admin typed that event's email goes
// to, on a request in status: the rule's To and Cc lists, and the management
// list when the event copies management. They go out as typed, without a
// visibility check; resolveRecipients adds the people the audience calls
// for, and the mail worker's check at send time (mayStillReceive) reads the
// same lists, so the two cannot drift apart.
//
// The send-time check reads the lists and the request's status as they are
// then, not as they were at queueing; it relies on the stale-state check
// (staleReason) having already dropped an email whose request moved to a
// status where the event's audience, such as the management copy, differs.
func typedRecipients(event string, cfg store.NotificationSetting, app store.MailSettings, status string) (to, cc []string) {
	to, cc = splitList(cfg.ToRecipients), splitList(cfg.CcRecipients)
	if audienceFor(event, cfg, status).copyManagement {
		cc = append(cc, splitList(app.ManagementRecipients)...)
	}
	return to, cc
}

// routesToHolder reports whether the Accounts half of an event's audience is
// the accountant holding the reservation rather than the whole group. The
// in-app and the email resolvers both ask it, so the two channels agree about
// who "the assigned accountant" is.
func routesToHolder(event string) bool {
	switch event {
	// Events about one specific reservation. Addressing the whole Accounts
	// group would chase several people about work that belongs to one, and for
	// reservation_reassigned the single right recipient is the *new* holder —
	// ReassignReservation moves processing_by, so by the time this fires the
	// column already names them.
	//
	// A partial review and a cancellation both keep processing_by set (the
	// request never left 'processing' before it got there), so the accountant
	// who recorded the shortfall or froze the payment is the one told. The
	// fallback to the whole group is what covers a request whose holder let
	// it go — reservation_released clears processing_by, and a request that
	// reached partial_review or cancellation_requested some other way has
	// nobody personally on the hook.
	//
	// request_assigned is about one assignment, so it goes to the assignee
	// (processing_by) alone; accountsUsers leaves its group empty so that an
	// unassigned request tells nobody rather than everyone.
	//
	// payment_reversed_accounts is sent once to each person it is for, the
	// payer and the holder the reversal ended, each named as the holder.
	//
	// request_comment tells the accountant holding the request, and nobody
	// else in Accounts (decision 13); accountsUsers leaves its group empty.
	//
	// reservation_moved_away is addressed to the previous holder, whom
	// internal/app names as the holder; accountsUsers leaves its group empty.
	case EventCancellationRequested, EventReminderStaleReservation,
		EventReservationReassigned, EventReservationMovedAway, EventRequestAssigned, EventPaymentPartialAccepted, EventPaymentPartialConcern,
		EventCancellationAccepted, EventCancellationDeclined, EventPaymentReversedAccounts,
		EventRequestComment:
		return true
	}
	return false
}

// urgentPrefix marks a holder's notice about an urgent request.
const urgentPrefix = "URGENT: "

// urgentForHolder reports whether event, on req, is the notice that hands an
// urgent request to the one person who now holds it (ruling R3-16): its
// assignment, or its reassignment to a new holder. That person's in-app
// title, and the email when it is addressed to them, start with
// urgentPrefix. Only they are marked; the urgent event itself is not sent
// again, so management is not copied a second time.
func urgentForHolder(event string, req store.Request) bool {
	return req.Urgent && req.ProcessingBy != nil &&
		(event == EventRequestAssigned || event == EventReservationReassigned)
}

// requestHref is the site-relative link to a request's page, or to the
// request list when the request has no id.
func requestHref(req store.Request) string {
	if req.ID == 0 {
		return "/requests"
	}
	return fmt.Sprintf("/requests/%d", req.ID)
}

// newRequestView loads what the templates need about a request: the names and
// emails of its requester, approver and reservation holder, its dates, and its
// linked payment if any. A person or payment that no longer exists leaves its
// fields empty rather than failing; any other database error is returned.
func (s *Service) newRequestView(ctx context.Context, req store.Request, app store.MailSettings) (RequestView, error) {
	requester, err := s.st.UserByID(ctx, req.RequesterID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return RequestView{}, err
	}
	manager, err := s.st.UserByID(ctx, req.ManagerID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return RequestView{}, err
	}
	v := RequestView{
		Number: req.Number, Treatment: req.Treatment, Type: req.Type,
		Project: req.Project, Head: req.Head, Payee: req.Vendor,
		Purpose: req.Purpose, Status: req.Status, OnHold: req.OnHold, VerbalPayable: req.VerbalPayable(), Amount: req.Amount, NeededBy: req.NeededBy,
		HolderName:    req.ProcessingByName,
		RequesterName: requester.Name, RequesterEmail: requester.Email,
		ManagerName: manager.Name, ManagerEmail: manager.Email,
		ActorName: manager.Name,
		Link:      cmp.Or(s.linkBase, app.BaseURL) + requestHref(req),
	}
	if actor, _ := ctx.Value(actorKey{}).(string); actor != "" {
		v.ActorName = actor
	}
	if req.ApprovedAmount != nil {
		v.ApprovedAmount = *req.ApprovedAmount
	}
	if req.ProcessingBy != nil && *req.ProcessingBy != 0 {
		holder, err := s.st.UserByID(ctx, *req.ProcessingBy)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return RequestView{}, err
		}
		v.HolderEmail = holder.Email
	}
	if req.SubmittedAt != nil {
		v.SubmittedOn = req.SubmittedAt.In(time.Local).Format("2006-01-02")
	}
	if req.ProcessingAt != nil {
		v.ProcessingOn = req.ProcessingAt.In(time.Local).Format("2006-01-02")
	}
	// No payment yet is the ordinary case for most events, so ErrNotFound is
	// an answer here, not a failure: the two paid fields simply stay empty.
	pay, err := s.st.PaymentForRequest(ctx, req.ID)
	switch {
	case err == nil:
		// Settlement messages describe the request total, including every installment.
		v.PaidAmount, v.PaidOn = req.PaidAmount, pay.PaidOn
		if v.Deductions, err = s.st.PaidDeductions(ctx, req.ID); err != nil {
			return RequestView{}, err
		}
		v.BankAmount = v.PaidAmount - store.DeductionsTotal(v.Deductions)
	case !errors.Is(err, store.ErrNotFound):
		return RequestView{}, err
	}
	if v.ReversedAmount, err = s.st.LastReversedAmount(ctx, req.ID); err != nil {
		return RequestView{}, err
	}
	return v, nil
}

// tokenPattern finds {{token}} placeholders in admin-written text.
var tokenPattern = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// templateFields is the one list of {{tokens}} an admin may use in a
// notification's subject or body, in the order the admin screen's hint shows
// them, with how each is filled from a RequestView. Adding a token here makes
// it both usable and listed.
var templateFields = []struct {
	name  string
	value func(RequestView) string
}{
	{"number", func(v RequestView) string { return v.Number }},
	{"amount", func(v RequestView) string { return money.FormatPaise(v.Amount) }},
	{"approved_amount", func(v RequestView) string { return money.FormatPaise(v.ApprovedAmount) }},
	{"payee", func(v RequestView) string { return v.Payee }},
	{"requester", func(v RequestView) string { return v.RequesterName }},
	{"approver", func(v RequestView) string { return v.ManagerName }},
	{"actor", func(v RequestView) string { return v.ActorName }},
	{"project", func(v RequestView) string { return v.Project }},
	{"head", func(v RequestView) string { return v.Head }},
	{"purpose", func(v RequestView) string { return v.Purpose }},
	{"status", func(v RequestView) string { return store.HeldStatusText(v.Status, v.OnHold) }},
	{"needed_by", func(v RequestView) string { return v.NeededBy }},
	{"submitted_on", func(v RequestView) string { return v.SubmittedOn }},
	{"processing_on", func(v RequestView) string { return v.ProcessingOn }},
	{"paid_amount", func(v RequestView) string { return money.FormatPaise(v.PaidAmount) }},
	{"paid_on", func(v RequestView) string { return v.PaidOn }},
	{"bank_amount", func(v RequestView) string { return money.FormatPaise(v.BankAmount) }},
	{"deductions", deductionsText},
	{"reversed_amount", func(v RequestView) string { return money.FormatPaise(v.ReversedAmount) }},
	{"after_reversal", func(v RequestView) string { return store.AfterReversal(v.Status, v.ManagerName, v.VerbalPayable) }},
	{"after_release", func(v RequestView) string { return store.AfterRelease(v.Status) }},
	{"after_decline", func(v RequestView) string { return store.AfterDecline(v.Status, v.OnHold, v.HolderName) }},
	{"dispute_outcome", func(v RequestView) string { return store.DisputeOutcome(v.Status, v.ManagerName, v.PaidAmount) }},
	{"holder", func(v RequestView) string { return v.HolderName }},
	{"link", func(v RequestView) string { return v.Link }},
}

// deductionsText is the {{deductions}} token: "₹2,000.00 TDS + ₹500.00 GST",
// or "none".
func deductionsText(v RequestView) string {
	if len(v.Deductions) == 0 {
		return "none"
	}
	parts := make([]string, len(v.Deductions))
	for i, d := range v.Deductions {
		parts[i] = money.FormatPaise(d.Amount) + " " + store.DeductionKindLabel(d.Kind)
	}
	return strings.Join(parts, " + ")
}

// notifyFields fills every template token from v, keyed by token name.
func notifyFields(v RequestView) map[string]string {
	fields := make(map[string]string, len(templateFields))
	for _, f := range templateFields {
		fields[f.name] = f.value(v)
	}
	return fields
}

// NotifyFieldNames lists the {{tokens}} an admin may use, in the order the
// notification rules screen shows them in its hint.
func NotifyFieldNames() []string {
	names := make([]string, len(templateFields))
	for i, f := range templateFields {
		names[i] = f.name
	}
	return names
}

// renderTemplate substitutes {{token}} placeholders. It deliberately does NOT
// execute Go templates: notification text is admin-editable, and an editable
// string that reaches text/template is an execution surface. An unrecognised
// token is an error, so a typo fails on save instead of silently emitting an
// empty string into an email nobody can debug.
func renderTemplate(tmpl string, v RequestView) (string, error) {
	fields := notifyFields(v)
	var bad []string
	out := tokenPattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		key := strings.TrimSpace(match[2 : len(match)-2])
		val, ok := fields[key]
		if !ok {
			bad = append(bad, key)
			return match
		}
		return val
	})
	if len(bad) > 0 {
		return "", fmt.Errorf("unknown template field(s): %s", strings.Join(bad, ", "))
	}
	return out, nil
}

// renderInAppBody renders the body template for the in-app notification
// centre, which is not paper: a line whose field came out empty is dropped
// instead of leaving a bare label ("Needed by:"), and the blank lines that
// leaves behind collapse to one paragraph break. Line breaks are kept; the
// centre shows them. A line of admin text with no token is always kept.
func renderInAppBody(tmpl string, v RequestView) (string, error) {
	fields := notifyFields(v)
	var lines []string
	for _, line := range strings.Split(tmpl, "\n") {
		empty := false
		for _, m := range tokenPattern.FindAllStringSubmatch(line, -1) {
			if val, ok := fields[strings.TrimSpace(m[1])]; ok && strings.TrimSpace(val) == "" {
				empty = true
			}
		}
		if empty {
			continue
		}
		out, err := renderTemplate(line, v)
		if err != nil {
			return "", err
		}
		out = strings.TrimRight(out, " \t\r")
		if out == "" && (len(lines) == 0 || lines[len(lines)-1] == "") {
			continue // no leading or doubled blank lines
		}
		lines = append(lines, out)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n"), nil
}

// ValidateTemplate reports whether admin-entered text uses only known tokens.
// The rules screen calls it on save so a typo is caught there.
func ValidateTemplate(tmpl string) error {
	_, err := renderTemplate(tmpl, RequestView{})
	return err
}

// splitList splits an admin-typed address list on commas, semicolons or new
// lines, lower-cases each address and drops empty ones.
func splitList(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if e := strings.ToLower(strings.TrimSpace(part)); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// dedupe returns the valid addresses of in, lower-cased, in order, without
// repeats and without any address already in alreadySeen. An address that is
// not a plain name@domain (a typo in an admin-typed list saved before lists
// were checked) is skipped, so it cannot cost everyone else the email.
func dedupe(alreadySeen, in []string) []string {
	seen := map[string]bool{}
	for _, e := range alreadySeen {
		seen[e] = true
	}
	var out []string
	for _, e := range in {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || seen[e] || !validAddress(e) {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	return out
}

// validAddress reports whether e is one bare address, such as name@example.com.
func validAddress(e string) bool {
	a, err := mail.ParseAddress(e)
	return err == nil && a.Name == "" && a.Address == e
}

// emails returns the users' non-empty email addresses.
func emails(users []store.User) []string {
	var out []string
	for _, u := range users {
		if u.Email != "" {
			out = append(out, u.Email)
		}
	}
	return out
}

// FromHeader builds the From header from the mail settings: the address
// with the sender name, quoted or encoded by net/mail so any name (a comma, a
// colon, another script) stays one mailbox (ruling R4-7), or just the address
// when no name is set. Control characters (a line break would start a new
// header) and the characters that delimit an address are dropped: the
// settings screen refuses them, but a value saved before it did must not
// reach the header. Workflow emails and the test email both use it.
func FromHeader(app store.MailSettings) string {
	unsafe := func(r rune) bool { return unicode.IsControl(r) || strings.ContainsRune(`<>"`, r) }
	clean := func(v string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if unsafe(r) {
				return -1
			}
			return r
		}, v))
	}
	name := clean(app.SMTPFromName)
	addr := clean(app.SMTPFromAddr)
	if name != "" && addr != "" {
		return (&mail.Address{Name: name, Address: addr}).String()
	}
	return addr
}
