package app

import (
	"fmt"
	"html/template"
	"strings"

	"fervidbudget/internal/money"
	"fervidbudget/internal/notify"
	"fervidbudget/internal/store"
)

// templateFuncs returns the functions the page templates can call, such as
// {{money .Amount}} or {{plural .Count "head" "heads"}}. The templates are
// parsed once at startup with this map, so a name used in a template but
// missing here fails at startup, not when the page is first opened.
func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"money":  money.FormatPaise,
		"static": staticURL,
		"short":  money.FormatShort,
		"date":   dateText,
		"datep":  datepText,
		"select": func(a, b string) template.HTMLAttr {
			if a == b {
				return "selected"
			}
			return ""
		},
		"check": func(v bool) template.HTMLAttr {
			if v {
				return "checked"
			}
			return ""
		},
		"voided":           func(p store.Payment) bool { return p.VoidedAt != nil },
		"usedPct":          usedPct,
		"usedText":         usedText,
		"dueClass":         dueClass,
		"dueText":          dueText,
		"dueDayIn":         dueDayIn,
		"trim":             strings.TrimSpace,
		"boolText":         boolText,
		"actionText":       actionText,
		"actionClass":      actionClass,
		"entityText":       entityText,
		"jsonPretty":       jsonPretty,
		"hasText":          hasText,
		"requiredAudience": store.RequiredAudience,
		"excludedAudience": store.ExcludedAudience,
		"mayUse":           mayUse,
		"fileSize":         fileSize,
		"barClass":         barClass,
		"varClass":         varClass,
		"statusText":       statusText,
		"reportDetailURL":  reportDetailURL,
		"budgetInputValue": budgetInputValue,
		"statusFor":        statusForView,
		"planStatusText":   planStatusText,
		"bankHiddenNotice": func() string { return bankHiddenNotice },
		"maskedAccount":    maskedAccount,
		"paymentMode":      paymentModeText,
		"vendorType":       vendorTypeText,
		"vendorStatus":     vendorStatusText,
		"monthLong":        monthLong,
		"monthKey":         monthKey,
		"categories":       categoryChain,
		"plural":           plural,
		"lockFrozenNote":   lockFrozenNote,
		// Payment requests. `deref` exists because several request columns are
		// nullable (*int64) and html/template cannot compare a pointer to an int.
		"deref": func(p *int64) int64 {
			if p == nil {
				return 0
			}
			return *p
		},
		// requiresKey round-trips a category row through the hidden "requires"
		// field, so the flags→key mapping is not re-derived in HTML.
		"requiresKey": func(c store.RecoverableCategory) string {
			switch {
			case c.RequiresProject && c.RequiresCounterparty:
				return "both"
			case c.RequiresProject:
				return "project"
			case c.RequiresCounterparty:
				return "counterparty"
			default:
				return "none"
			}
		},
		"notifGlyph":   notifGlyph,
		"notifBody":    notifBody,
		"notifOpen":    notifOpenLabel,
		"reqStatus":    requestStatusText,
		"heldStatus":   heldStatusText,
		"statusPill":   statusPill,
		"rowPill":      rowStatusPill,
		"typeLabel":    typeLabel,
		"recoverable":  recoverableLabel,
		"inWords":      amountInWords,
		"inWordsAsk":   amountInWordsAsk,
		"amountValue":  amountValue,
		"dateLong":     formatLongDate,
		"dayLong":      dayLong,
		"requestTypes": func() []requestTypeOption { return requestTypeOptions },
		// The list filters offer every type, including Statutory payment,
		// whose chooser card only some users see.
		"requestTypeFilters": func() []requestTypeOption {
			return append(append([]requestTypeOption(nil), requestTypeOptions...), requestTypeOption{Key: "statutory", Label: requestTypeLabels["statutory"]})
		},
		"requestTabs":  func() []requestTab { return requestTabs },
		"searchCount":  searchCount,
		"approvalTabs": func() []approvalTab { return approvalTabs },
		"threadDot":    threadDot,
		"threadGlyph":  threadGlyph,
		"threadValue":  threadValue,
		"threadField":  threadField,
		"bodyLines":    bodyLines,
		"fileKind":     fileKind,
		// Payment linking and settlement. Display only: every rule these
		// read from is enforced in the store.
		"hhmm":               hhmm,
		"since":              since,
		"reservedLabel":      reservedLabel,
		"stale":              stale,
		"staleAge":           staleAge,
		"activeHold":         activeHold,
		"sub":                subPaise,
		"approvedOf":         approvedOf,
		"afterReversal":      store.AfterReversal,
		"firstPaidOn":        firstPaidOn,
		"trailAction":        trailAction,
		"auditTone":          auditTone,
		"auditGlyph":         auditGlyph,
		"auditPhrase":        auditPhrase,
		"trailBody":          trailBody,
		"initials":           initials,
		"roleAuditChanges":   roleAuditChanges,
		"auditChanges":       auditChanges,
		"auditSummary":       auditSummary,
		"vendorAuditChanges": vendorAuditChanges,
		"approverAvailable":  approverAvailable,
		"vendorReturnBack":   vendorReturnBack,
		"vendorAddHref":      vendorAddHref,

		// Paid on verbal approval (CR-01): verbal_display.go.
		"verbalApproval":   verbalApprovalText,
		"verbalHow":        store.VerbalHowPhrase,
		"approvalRecorded": approvalRecordedText,
		"verbalLedgerPill": verbalLedgerPill,
		"verbalPill":       verbalPill,
		// Configuration. The screen renders this table, so adding a section
		// means appending to it and nothing else.
		"configSections": func() []ConfigSection { return configSections },
		// The audit screen's two filters. Built from the strings the store
		// actually writes, so an option always matches the rows it selects.
		"auditEntities":    auditEntities,
		"auditActions":     auditActions,
		"waitingOn":        waitingOn,
		"cantActMark":      cantActMark,
		"declineReturnsTo": declineReturnsTo,
		"declineSubmit":    declineSubmit,
		"sentence":         sentence,
		"withStop":         withStop,
		"notifAudience":    notify.AudienceText,
		// V-bud-02: whether a retired head is worth a mark on this request.
		"retiredMatters": retiredChargeMatters,
		// The requests list's pager arithmetic. `sub` is already taken by the money
		// subtraction the settlement screens use, and an offset can never go
		// negative, so these two are their own pair.
		"add": func(a, b int) int { return a + b },
		"sub0": func(a, b int) int {
			if b <= 0 || a-b < 0 {
				return 0
			}
			return a - b
		},
		"card": func(r store.Request, viewerID int64, perms store.PermissionSet) requestCardData {
			return requestCardData{Req: r, ViewerID: viewerID, Perms: perms}
		},
		// dict builds the argument for a shared partial from key/value pairs:
		// {{template "sheet_foot" (dict "ID" "x-sheet" "Submit" "Save")}}.
		"dict": templateDict,
		// CR-03/05: a statutory request's list pill (statutory_request.go).
		"statutoryPill": statutoryPill,
	}
}

// templateDict turns ("key", value, "key", value, …) into a map, so a
// template can pass several named values to a partial. An odd number of
// arguments or a non-string key is an error, which fails the page render.
func templateDict(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("dict: odd number of arguments (%d)", len(pairs))
	}
	m := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key %v is not a string", pairs[i])
		}
		m[key] = pairs[i+1]
	}
	return m, nil
}
