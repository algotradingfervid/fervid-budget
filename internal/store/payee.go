// payee.go is the one home of the payee rule (leak fix d-L04, e-L01, e-L02):
// who a request or payment pays, as every screen, export and search names it.
//
//   - A vendor is named by its current name, through vendor_id.
//   - A reimbursement or employee advance pays the person who raised it
//     (forcesRequesterPayee), named by their current name through
//     requester_id.
//   - Anything else (a deposit's counterparty, a statutory authority, a legacy
//     ledger payment with no vendor) is named by the payee text stored with it.
//
// So renaming a vendor or a person renames them everywhere, and the stored
// text is only a fallback for the rows with no record to follow. A vendor's
// totals and Payments tab follow vendor_id alone, never the payee text (see
// vendorPaidCTE).

package store

// employeePayeeTypesSQL are the request types forcesRequesterPayee names: their
// payee is always the requester.
const employeePayeeTypesSQL = `('reimbursement','employee_advance')`

// requestPayeeSQL is the display payee of the request aliased r, with v the
// vendor LEFT JOINed on r.vendor_id and ru the user joined on r.requester_id.
const requestPayeeSQL = `COALESCE(NULLIF(v.name,''),CASE WHEN r.type IN ` + employeePayeeTypesSQL +
	` THEN NULLIF(ru.name,'') END,r.vendor_payee,'')`

// requestPayeeMatchSQL is a search on requestPayeeSQL for the request aliased
// r: its vendor by current name, a reimbursement's or employee advance's
// requester by current name, and only otherwise the stored payee text, so a
// renamed vendor or person is found by the name the row shows and never by
// the text stored before the rename (r2b-L05). Each name is matched once in
// its own small table. It takes the needle's pattern three times.
func requestPayeeMatchSQL(r string, n likeNeedle) string {
	return `(` + r + `.vendor_id IN (SELECT id FROM vendors WHERE ` + n.like("name") + `)
 OR (` + r + `.type IN ` + employeePayeeTypesSQL + ` AND ` + r + `.requester_id IN (SELECT id FROM users WHERE ` + n.like("name") + `))
 OR (` + r + `.vendor_id IS NULL AND ` + r + `.type NOT IN ` + employeePayeeTypesSQL + ` AND ` + n.like(r+".vendor_payee") + `))`
}

// paymentPayeeSQL is the display payee of the payment aliased py, with r its
// request LEFT JOINed on py.request_id. A payment's vendor_id is its own (a
// payment settling a vendor request carries the request's).
func paymentPayeeSQL(py, r string) string {
	return `COALESCE((SELECT NULLIF(pyv.name,'') FROM vendors pyv WHERE pyv.id=` + py + `.vendor_id),
		CASE WHEN ` + r + `.type IN ` + employeePayeeTypesSQL + ` THEN (SELECT NULLIF(pyu.name,'') FROM users pyu WHERE pyu.id=` + r + `.requester_id) END,
		NULLIF(` + py + `.vendor_payee,''),'')`
}

// paymentPayeeMatchSQL is a ledger search on paymentPayeeSQL: the payment's
// vendor by its current name, an employee payment's requester by their
// current name, and only otherwise the stored payee text. Each name is matched
// once in its own small table, joiners ignored by n's rule (decision 7). It
// takes n's pattern three times, lower-cased by the caller's rule (see
// paymentWhere).
func paymentPayeeMatchSQL(py, r string, n likeNeedle) string {
	return `(` + py + `.vendor_id IN (SELECT id FROM vendors WHERE ` + n.like("lower(name)") + `)
 OR (` + r + `.type IN ` + employeePayeeTypesSQL + ` AND ` + r + `.requester_id IN (SELECT id FROM users WHERE ` + n.like("lower(name)") + `))
 OR (` + py + `.vendor_id IS NULL AND COALESCE(` + r + `.type,'') NOT IN ` + employeePayeeTypesSQL + ` AND ` + n.like("lower(COALESCE("+py+".vendor_payee,''))") + `))`
}

// payeeVendorSQL is the vendor a typed ledger payee names, for linking a
// legacy direct payment when it is written: the one vendor whose name equals
// the payee exactly (trimmed, any case), or NULL when none or several do. The
// link is stored, so a vendor created or renamed later never takes it over.
// It takes the payee text as its one argument.
const payeeVendorSQL = `(SELECT CASE WHEN COUNT(*)=1 THEN MIN(pvl.id) END FROM vendors pvl
	WHERE lower(trim(pvl.name))=lower(trim(?)) AND trim(?)<>'')`
