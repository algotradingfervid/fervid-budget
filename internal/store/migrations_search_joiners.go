package store

import "database/sql"

// upSearchJoiners is migration v77 (decision 7), safe to re-run. Search
// ignores ZWJ and ZWNJ when matching (search_match.go), so request_search,
// the trigram index in front of the request list's LIKE search (v38), holds
// its text with them removed: a word typed without a joiner then finds a
// title stored with one, and the other way round. The stored requests keep
// their joiners. The index is rebuilt from the requests, and its triggers are
// re-created to write joiner-free text on every insert, edit and rename.
//
// Self-contained: it does not call upRequestSearch, whose text it replaces.
func upSearchJoiners(tx *sql.Tx) error {
	// j removes the joiners from one text expression.
	j := func(expr string) string {
		return `replace(replace(` + expr + `,char(8205),''),char(8204),'')`
	}
	row := `SELECT r.id, ` + j(`r.number`) + `, ` + j(`r.short_title`) + `, ` + j(`r.purpose`) + `, ` + j(`r.invoice_no`) + `,
 ` + j(`COALESCE((SELECT v.name FROM vendors v WHERE v.id=r.vendor_id), r.vendor_payee)`) + `,
 ` + j(`(SELECT u.name FROM users u WHERE u.id=r.requester_id)`) + `
 FROM payment_requests r`
	_, err := tx.Exec(`
CREATE VIRTUAL TABLE IF NOT EXISTS request_search USING fts5(number, short_title, purpose, invoice_no, payee, requester, tokenize='trigram');
DELETE FROM request_search;
INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + `;
DROP TRIGGER IF EXISTS request_search_insert;
DROP TRIGGER IF EXISTS request_search_update;
DROP TRIGGER IF EXISTS request_search_delete;
DROP TRIGGER IF EXISTS request_search_vendor_name;
DROP TRIGGER IF EXISTS request_search_requester_name;
CREATE TRIGGER request_search_insert AFTER INSERT ON payment_requests BEGIN
 INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + ` WHERE r.id=NEW.id;
END;
CREATE TRIGGER request_search_update AFTER UPDATE OF id, number, short_title, purpose, invoice_no, vendor_id, vendor_payee, requester_id ON payment_requests
 WHEN OLD.id IS NOT NEW.id OR OLD.number IS NOT NEW.number OR OLD.short_title IS NOT NEW.short_title OR OLD.purpose IS NOT NEW.purpose
 OR OLD.invoice_no IS NOT NEW.invoice_no OR OLD.vendor_id IS NOT NEW.vendor_id OR OLD.vendor_payee IS NOT NEW.vendor_payee
 OR OLD.requester_id IS NOT NEW.requester_id BEGIN
 DELETE FROM request_search WHERE rowid=OLD.id;
 INSERT INTO request_search(rowid, number, short_title, purpose, invoice_no, payee, requester) ` + row + ` WHERE r.id=NEW.id;
END;
CREATE TRIGGER request_search_delete AFTER DELETE ON payment_requests BEGIN
 DELETE FROM request_search WHERE rowid=OLD.id;
END;
CREATE TRIGGER request_search_vendor_name AFTER UPDATE OF name ON vendors WHEN OLD.name IS NOT NEW.name BEGIN
 UPDATE request_search SET payee=` + j(`NEW.name`) + ` WHERE rowid IN (SELECT id FROM payment_requests WHERE vendor_id=NEW.id);
END;
CREATE TRIGGER request_search_requester_name AFTER UPDATE OF name ON users WHEN OLD.name IS NOT NEW.name BEGIN
 UPDATE request_search SET requester=` + j(`NEW.name`) + ` WHERE rowid IN (SELECT id FROM payment_requests WHERE requester_id=NEW.id);
END;`)
	return err
}
