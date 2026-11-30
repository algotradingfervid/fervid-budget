package app

// The permission matrix on the Roles screen. The screen draws 9 rows (areas
// of the product) by 7 columns (view, create, edit, approve, process, cancel,
// export); underneath are 23 resources with their own action lists. This file
// is the only place the two are mapped onto each other. Enforcement never
// uses it: permissions are stored and checked one (resource, action) pair at
// a time.
//
// A cell stands for a set of those pairs, and ticking it grants or revokes
// all of them. Each row also has an Advanced list of its individual actions
// for finer control. A cell with no action for its column shows a dash
// instead of a checkbox.
//
// Three resources are placed by where their controls appear
// (permmap_test.go checks every resource and action has exactly one place):
//
//	attachment      -> Payment requests. The uploader appears on the request
//	                   form and on payment entry; one grant governs both.
//	project, head   -> Budgets & variance grid. Projects and heads are the two
//	                   axes of the grid and of every budget row.

import (
	"strings"

	"fervidbudget/internal/store"
)

// permColumn is one column of the matrix.
type permColumn struct {
	Key   string
	Label string
}

// permColumns is the fixed column set of the approved matrix, in order.
var permColumns = []permColumn{
	{Key: "view", Label: "View"},
	{Key: "create", Label: "Create"},
	{Key: "edit", Label: "Edit"},
	{Key: "approve", Label: "Approve"},
	{Key: "process", Label: "Process"},
	{Key: "cancel", Label: "Cancel"},
	{Key: "export", Label: "Export"},
}

// permGroupDef is one row of the matrix: the resources it owns and, per
// column key, the grants behind that cell.
type permGroupDef struct {
	Key       string
	Label     string
	Resources []string
	Cells     map[string][]store.Grant
}

// permGroups is the 9-row presentation map. Every canonical resource is owned
// by exactly one row and every canonical action by exactly one cell.
var permGroups = []permGroupDef{
	{
		Key:       "requests",
		Label:     "Payment requests",
		Resources: []string{"request", "approval", "attachment"},
		Cells: map[string][]store.Grant{
			"view":   {{Resource: "request", Action: "view"}, {Resource: "attachment", Action: "view"}},
			"create": {{Resource: "request", Action: "create"}, {Resource: "request", Action: "reraise"}, {Resource: "attachment", Action: "create"}},
			"edit":   {{Resource: "request", Action: "edit"}, {Resource: "request", Action: "comment"}},
			"approve": {
				{Resource: "approval", Action: "approve"}, {Resource: "approval", Action: "reject"},
				{Resource: "approval", Action: "return"}, {Resource: "approval", Action: "reassign"},
				{Resource: "approval", Action: "accept_partial"},
			},
			// Withdrawal by the raiser, cancellation of a live request and the
			// approver's decision on that cancellation are one control on the
			// screen: "may take a request out of the pipeline".
			"cancel": {
				{Resource: "request", Action: "withdraw"}, {Resource: "request", Action: "cancel"},
				{Resource: "approval", Action: "cancel"},
			},
			// Raising a statutory payment (CR-03/05) is the Accounts Manager's,
			// not every requester's, so it is not part of Create.
			"process": {{Resource: "request", Action: "create_statutory"}},
		},
	},
	{
		Key:       "payments",
		Label:     "Payments",
		Resources: []string{"payment"},
		Cells: map[string][]store.Grant{
			"view":   {{Resource: "payment", Action: "view"}},
			"create": {{Resource: "payment", Action: "create"}},
			"edit":   {{Resource: "payment", Action: "edit"}},
			// Paying an urgent request on the approver's verbal approval stands
			// in for the approval (CR-01), so it is not part of Process.
			"approve": {{Resource: "payment", Action: "pay_verbal"}},
			"process": {
				{Resource: "payment", Action: "process"}, {Resource: "payment", Action: "settle"},
				{Resource: "payment", Action: "mark_partial"}, {Resource: "payment", Action: "hold"},
			},
			// Reversing a payment recorded against a request (and correcting
			// its reference) undoes a payment, as voiding a ledger row does.
			"cancel": {{Resource: "payment", Action: "void"}, {Resource: "payment", Action: "reverse"}},
		},
	},
	{
		Key:       "reservations",
		Label:     "Reservations",
		Resources: []string{"reservation", "accounts_review"},
		Cells: map[string][]store.Grant{
			"create": {{Resource: "reservation", Action: "reserve"}},
			// Accounts review (CR-03/05): approve a request for payment and
			// assign it to a colleague, or send it back to its approver.
			"approve": {
				{Resource: "accounts_review", Action: "approve"}, {Resource: "accounts_review", Action: "return"},
				{Resource: "reservation", Action: "assign"},
			},
			"edit":   {{Resource: "reservation", Action: "reassign"}},
			"cancel": {{Resource: "reservation", Action: "release"}},
		},
	},
	{
		Key:       "recoverables",
		Label:     "Recoverables",
		Resources: []string{"recoverable_report", "recoverable_category"},
		Cells: map[string][]store.Grant{
			"view":   {{Resource: "recoverable_report", Action: "view"}, {Resource: "recoverable_category", Action: "view"}},
			"create": {{Resource: "recoverable_category", Action: "create"}},
			"edit":   {{Resource: "recoverable_category", Action: "edit"}},
			"cancel": {{Resource: "recoverable_category", Action: "delete"}},
			"export": {{Resource: "recoverable_report", Action: "export"}},
		},
	},
	{
		Key:       "vendors",
		Label:     "Vendors",
		Resources: []string{"vendor"},
		Cells: map[string][]store.Grant{
			"view":   {{Resource: "vendor", Action: "view"}},
			"create": {{Resource: "vendor", Action: "create"}},
			"edit":   {{Resource: "vendor", Action: "edit"}},
		},
	},
	{
		Key:       "vendor-bank",
		Label:     "Vendor bank details",
		Resources: []string{"vendor_bank"},
		Cells: map[string][]store.Grant{
			"view": {{Resource: "vendor_bank", Action: "view"}},
			"edit": {{Resource: "vendor_bank", Action: "edit"}},
		},
	},
	{
		Key:       "budgets",
		Label:     "Budgets & variance grid",
		Resources: []string{"budget", "grid", "month", "project", "head"},
		Cells: map[string][]store.Grant{
			"view": {
				{Resource: "budget", Action: "view"}, {Resource: "grid", Action: "view"},
				{Resource: "month", Action: "view"}, {Resource: "project", Action: "view"},
				{Resource: "head", Action: "view"},
			},
			"create":  {{Resource: "month", Action: "create"}, {Resource: "project", Action: "create"}, {Resource: "head", Action: "create"}},
			"edit":    {{Resource: "budget", Action: "edit"}, {Resource: "project", Action: "edit"}, {Resource: "head", Action: "edit"}},
			"process": {{Resource: "month", Action: "lock"}},
			"export":  {{Resource: "grid", Action: "export"}},
		},
	},
	{
		Key:       "reports",
		Label:     "Reports",
		Resources: []string{"report"},
		Cells: map[string][]store.Grant{
			"view":   {{Resource: "report", Action: "view"}},
			"export": {{Resource: "report", Action: "export"}},
		},
	},
	{
		Key:       "administration",
		Label:     "Administration",
		Resources: []string{"user", "role", "notification", "config", "statutory_category", "audit", "backup"},
		Cells: map[string][]store.Grant{
			"view": {
				{Resource: "user", Action: "view"}, {Resource: "role", Action: "view"},
				{Resource: "notification", Action: "view"}, {Resource: "config", Action: "view"},
				{Resource: "statutory_category", Action: "view"},
				{Resource: "audit", Action: "view"}, {Resource: "backup", Action: "view"},
			},
			"create": {{Resource: "user", Action: "create"}, {Resource: "role", Action: "create"}, {Resource: "backup", Action: "create"}},
			"edit": {
				{Resource: "user", Action: "edit"}, {Resource: "role", Action: "edit"},
				{Resource: "notification", Action: "edit"}, {Resource: "config", Action: "edit"},
				{Resource: "statutory_category", Action: "edit"},
			},
			"cancel": {{Resource: "role", Action: "delete"}},
		},
	},
}

// permActionLabels names the Advanced entries whose derived label
// ("<Entity> · <action>") would not say what the permission does.
var permActionLabels = map[store.Grant]string{
	{Resource: "payment", Action: "pay_verbal"}:       "Pay urgent requests on verbal approval",
	{Resource: "payment", Action: "reverse"}:          "Reverse a request's payment or correct its reference",
	{Resource: "accounts_review", Action: "approve"}:  "Accounts review: approve and assign",
	{Resource: "accounts_review", Action: "return"}:   "Accounts review: send back",
	{Resource: "reservation", Action: "assign"}:       "Reservations: assign",
	{Resource: "request", Action: "create_statutory"}: "Requests: raise statutory payments",
}

// permActionLabel is the Advanced label for one canonical action.
func permActionLabel(resource, action string) string {
	if label, ok := permActionLabels[store.Grant{Resource: resource, Action: action}]; ok {
		return label
	}
	return entityText(resource) + " · " + strings.ReplaceAll(action, "_", " ")
}

// permAdvanced is one canonical action inside a row's Advanced disclosure.
// Cell is the "<group>:<column>" value of the cell that also covers it, so the
// screen can keep the two in step; it is empty for an action no cell reaches.
type permAdvanced struct {
	Resource string
	Action   string
	Label    string
	Cell     string
	Granted  bool
}

// permCell is one drawn cell of a role's matrix.
type permCell struct {
	Column    string
	Label     string
	Value     string // "<group>:<column>" — the submitted form value
	Available bool   // false renders an em dash instead of a checkbox
	Granted   bool   // every canonical action behind the cell is held
	Partial   bool   // some, but not all, are held
}

// permRow is one drawn row of a role's matrix, with its cells, its Advanced
// list and its data-scope control when it has one.
type permRow struct {
	Key           string
	Label         string
	Cells         []permCell
	Advanced      []permAdvanced
	Held          int    // canonical grants the role holds in this row — the mobile "N of M" badge
	Total         int    // canonical grants the row maps
	Scoped        bool   // the row owns a data-scoped resource
	ScopeResource string // which one; the form field is "scope_" + this
	Scope         string // "", "own", "assigned" or "all"
}

// permGroup finds a matrix row by its key.
func permGroup(key string) (permGroupDef, bool) {
	for _, group := range permGroups {
		if group.Key == key {
			return group, true
		}
	}
	return permGroupDef{}, false
}

// actionsFor lists the canonical actions the row maps for one of its resources,
// in column order and deduplicated. It is what the Advanced disclosure
// enumerates. Deriving it from the cells rather than from a second copy of the
// vocabulary keeps permGroups the only place a grant is written down;
// permmap_test.go is what proves the derivation misses nothing canonical.
func (g permGroupDef) actionsFor(resource string) []string {
	var out []string
	seen := map[string]bool{}
	for _, column := range permColumns {
		for _, grant := range g.Cells[column.Key] {
			if grant.Resource != resource || seen[grant.Action] {
				continue
			}
			seen[grant.Action] = true
			out = append(out, grant.Action)
		}
	}
	return out
}

// isScopedResource reports whether a resource carries a data scope. store keeps
// its scopedResources set unexported and exposes only ValidScope, which is true
// for exactly the scoped resources when handed a valid scope value.
func isScopedResource(resource string) bool {
	return store.ValidScope(resource, store.ScopeAll)
}

// scopedMatrixResources lists, in row order, the data-scoped resources the
// matrix draws a scope control for — which is exactly the set the save handler
// reads a "scope_<resource>" field for. store keeps scopedResources unexported
// and exports no enumerator, so the matrix's own rows are the enumeration and
// isScopedResource is what makes it authoritative.
func scopedMatrixResources() []string {
	var out []string
	seen := map[string]bool{}
	for _, group := range permGroups {
		for _, resource := range group.Resources {
			if seen[resource] || !isScopedResource(resource) {
				continue
			}
			seen[resource] = true
			out = append(out, resource)
		}
	}
	return out
}

// cellGrants is the set of canonical grants behind one submitted
// "<group>:<column>" cell value. An unknown row, an unknown column and a cell
// with no canonical action all answer nil, so a hand-crafted POST can never
// invent a grant.
func cellGrants(raw string) []store.Grant {
	parts := strings.SplitN(raw, ":", 2)
	if len(parts) != 2 {
		return nil
	}
	group, ok := permGroup(parts[0])
	if !ok {
		return nil
	}
	return group.Cells[parts[1]]
}

// expandCells turns submitted cell values into the full set of canonical
// grants behind them, deduplicated.
func expandCells(cells []string) []store.Grant {
	var out []store.Grant
	seen := map[store.Grant]bool{}
	for _, raw := range cells {
		for _, grant := range cellGrants(raw) {
			if seen[grant] {
				continue
			}
			seen[grant] = true
			out = append(out, grant)
		}
	}
	return out
}

// buildPermMatrix renders one role's stored grants and scopes as the drawn
// matrix. Both the desktop table and the mobile accordion are built from this
// one result, so they can never disagree.
func buildPermMatrix(grants []store.Grant, scopes []store.ScopeGrant) []permRow {
	held := map[store.Grant]bool{}
	for _, grant := range grants {
		held[grant] = true
	}
	scope := map[string]string{}
	for _, sc := range scopes {
		scope[sc.Resource] = sc.Scope
	}

	rows := make([]permRow, 0, len(permGroups))
	for _, group := range permGroups {
		row := permRow{Key: group.Key, Label: group.Label}
		columnOf := map[store.Grant]string{}
		for _, column := range permColumns {
			behind := group.Cells[column.Key]
			cell := permCell{
				Column:    column.Key,
				Label:     column.Label,
				Value:     group.Key + ":" + column.Key,
				Available: len(behind) > 0,
			}
			got := 0
			for _, grant := range behind {
				columnOf[grant] = column.Key
				if held[grant] {
					got++
				}
			}
			cell.Granted = cell.Available && got == len(behind)
			cell.Partial = got > 0 && !cell.Granted
			row.Cells = append(row.Cells, cell)
		}
		for _, resource := range group.Resources {
			for _, action := range group.actionsFor(resource) {
				grant := store.Grant{Resource: resource, Action: action}
				cell := ""
				if column, ok := columnOf[grant]; ok {
					cell = group.Key + ":" + column
				}
				row.Advanced = append(row.Advanced, permAdvanced{
					Resource: resource,
					Action:   action,
					Label:    permActionLabel(resource, action),
					Cell:     cell,
					Granted:  held[grant],
				})
				// The badge counts grants, not cells: a row whose cells are all
				// partial holds real permissions and must not read "0 of 5".
				row.Total++
				if held[grant] {
					row.Held++
				}
			}
			if isScopedResource(resource) {
				row.Scoped = true
				row.ScopeResource = resource
				row.Scope = scope[resource]
			}
		}
		rows = append(rows, row)
	}
	return rows
}
