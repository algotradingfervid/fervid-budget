package notify

import (
	"context"
	"reflect"
	"testing"

	"fervidbudget/internal/store"
)

// request_verbal_approval fires while the request is still pending, and it is
// addressed to Accounts as well as the approver: Accounts may pay on it now.
// The pending/approved split in audienceFor belongs to request_urgent only, so
// it must not drop Accounts here. The rule is read as seeded, so the seeded
// flags and the audience rule are checked together.
func TestVerbalApprovalOnAPendingRequestReachesTheApproverAndAccounts(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	cfg, err := st.NotificationSetting(ctx, EventRequestVerbalApproval)
	if err != nil {
		t.Fatalf("seeded %s rule: %v", EventRequestVerbalApproval, err)
	}
	req := store.Request{RequesterID: 1, ManagerID: 2, Status: "pending"}
	if got, want := resolveInAppUsers(EventRequestVerbalApproval, cfg, req, []int64{5, 6}), []int64{2, 5, 6}; !reflect.DeepEqual(got, want) {
		t.Fatalf("in-app recipients = %v, want the approver and the Accounts group %v", got, want)
	}
	v := RequestView{Status: "pending", RequesterEmail: "req@test", ManagerEmail: "mgr@test"}
	to, cc := resolveRecipients(EventRequestVerbalApproval, cfg, store.MailSettings{ManagementRecipients: "boss@test"}, v, []string{"acct@test"})
	if want := []string{"mgr@test", "acct@test"}; !reflect.DeepEqual(to, want) {
		t.Fatalf("email To = %v, want %v", to, want)
	}
	if len(cc) != 0 {
		t.Fatalf("email Cc = %v, want nobody copied", cc)
	}
}

// approval_to_record tells the approver and the requester once Accounts has
// acted on the verbal approval (the request is then processing).
func TestApprovalToRecordReachesTheApproverAndRequester(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	cfg, err := st.NotificationSetting(ctx, EventApprovalToRecord)
	if err != nil {
		t.Fatalf("seeded %s rule: %v", EventApprovalToRecord, err)
	}
	req := store.Request{RequesterID: 1, ManagerID: 2, Status: "processing"}
	if got, want := resolveInAppUsers(EventApprovalToRecord, cfg, req, []int64{5, 6}), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("in-app recipients = %v, want requester and approver %v", got, want)
	}
}
