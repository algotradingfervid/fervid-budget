package app

// CSV downloads. Every export builds its header and rows, records its own
// "export" audit row, and hands the rows to sendCSV, or writes them one by one
// through streamCSV when the list can be long. Text cells go through
// csvText, which stops a cell being read as a spreadsheet
// formula; money cells go through csvAmount.

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// sendCSV answers with header and rows as a downloadable CSV file called
// filename. See streamCSV.
func (a *App) sendCSV(w http.ResponseWriter, r *http.Request, filename string, header []string, rows [][]string) {
	a.streamCSV(w, r, filename, header, func(write func([]string) error) error {
		for _, row := range rows {
			if err := write(row); err != nil {
				return err
			}
		}
		return nil
	})
}

// streamCSV answers with a downloadable CSV file called filename: header, then
// each row fill writes, sent as fill produces it rather than built in memory
// first (R2-26). The file starts with a UTF-8 byte-order mark: without one,
// Excel reads the file in the system code page and garbles ₹ and any name
// outside ASCII.
//
// Nothing is sent until fill writes its first row (or returns with none), so
// a failure before then still answers with an error page. A failure after it
// aborts the response, so the download fails instead of ending as a short
// file that looks complete.
func (a *App) streamCSV(w http.ResponseWriter, r *http.Request, filename string, header []string, fill func(write func([]string) error) error) {
	var out *csv.Writer
	start := func() error {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		if _, err := io.WriteString(w, "\uFEFF"); err != nil {
			return err
		}
		out = csv.NewWriter(w)
		return out.Write(header)
	}
	err := fill(func(row []string) error {
		if out == nil {
			if err := start(); err != nil {
				return err
			}
		}
		return out.Write(row)
	})
	if err == nil && out == nil {
		err = start()
	}
	if err == nil {
		out.Flush()
		err = out.Error()
	}
	switch {
	case err == nil:
	case out == nil:
		a.respondError(w, r, http.StatusInternalServerError, "The export could not be generated.", err)
	default:
		a.log.ErrorContext(r.Context(), "csv export aborted", "request_id", requestID(r), "file", filename, "error", err)
		panic(http.ErrAbortHandler)
	}
}

// csvAmount writes paise as plain rupees with two decimals, such as 150000.00
// or -12.50: no ₹ sign and no digit grouping, so a spreadsheet reads the cell
// as a number.
func csvAmount(paise int64) string {
	sign := ""
	if paise < 0 {
		sign, paise = "-", -paise
	}
	return fmt.Sprintf("%s%d.%02d", sign, paise/100, paise%100)
}

// csvText makes a value safe for a CSV cell that a spreadsheet will open. A
// value that a spreadsheet would treat as a formula (starting with = + - or @,
// after any leading blanks or byte-order mark), that starts with a byte-order
// mark, or that contains a tab or line break, is prefixed with an apostrophe
// so it is shown as plain text.
func csvText(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n\uFEFF")
	if strings.ContainsAny(value, "\t\r\n") || strings.HasPrefix(value, "\uFEFF") || (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + value
	}
	return value
}
