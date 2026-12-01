package app

// Wrappers that sit between a route's permission gate and its handler:
// the form parser with the CSRF check, the plain body-size cap, and the
// "any one of these permissions" gate.

import (
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"

	"fervidbudget/internal/auth"
)

// requireAnyOf is RequirePermission for a route whose action depends on the
// submitted form (such as POST /users: create or edit). It lets through a
// caller holding at least one of actions on resource and refuses everyone
// else with the same 403 and sentence RequirePermission uses, before the form
// is read. The handler must still check the exact action it needs.
func (a *App) requireAnyOf(resource string, actions []string, next http.Handler) http.Handler {
	return a.auth.RequireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := auth.CurrentUser(r)
		for _, action := range actions {
			if a.auth.Can(u, resource, action) {
				next.ServeHTTP(w, r)
				return
			}
		}
		a.respondError(w, r, http.StatusForbidden, "You do not have permission to perform this action.", nil)
	}))
}

// requireRaise is RequirePermission("request", "create") for the New request
// screens and their save. The refusal says who may raise requests, since
// someone reaching them from a bookmark or a shared link sees no New request
// button and would not otherwise know why (reqj-F29).
func (a *App) requireRaise(next http.Handler) http.Handler {
	return a.auth.RequireLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.auth.Can(auth.CurrentUser(r), "request", "create") {
			a.respondError(w, r, http.StatusForbidden, msgRaiseNeedsRequester, nil)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// msgRaiseNeedsRequester is requireRaise's refusal: the permission gate's
// own sentence, which the access audit matches, then who may raise requests.
const msgRaiseNeedsRequester = "You do not have permission to perform this action. Raising requests needs the Requester role. Ask an administrator to add it to your account."

// withBodyCap caps the request body at requestBodyLimit, like withCSRF, but
// checks no token. It is for POST /login, which has no session and so no
// token, but must not read an unlimited body.
func (a *App) withBodyCap(fn func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, requestBodyLimit(r))
		fn(w, r)
	}
}

// uploadTooLargeMessage is the 413 sentence for an upload whose body passed
// maxRequestBodyBytes, naming the attachment limit. The form could not be
// read, so it cannot be drawn again; the error page offers Go back.
func (a *App) uploadTooLargeMessage(r *http.Request) string {
	limitMB, err := a.attachmentLimitMB(r)
	if err != nil {
		a.log.WarnContext(r.Context(), "attachment limit unreadable for the too-large page", "request_id", requestID(r), "error", err)
		limitMB = normalizedAttachmentLimit("")
	}
	return fmt.Sprintf("The file you attached is too large to send. Files must be %d MiB or smaller. Go back, choose a smaller file and send the form again.", limitMB)
}

// withCSRF wraps every form POST except sign-in itself. In order, it:
//
//  1. caps the body at requestBodyLimit, less an ordinary form's query string;
//  2. parses the form, multipart (parseCappedMultipart) or urlencoded (413
//     when too large, including a multipart form whose query and text parts
//     pass maxFormTextBytes; 400 when unreadable);
//  3. checks the CSRF token (403 "Your form session expired" when wrong);
//  4. for a path under /requests/{id}, answers 404 unless the caller may see
//     that request, so request handlers can rely on it being visible;
//  5. calls fn, and afterwards deletes any uploaded temporary files.
func (a *App) withCSRF(fn func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := requestBodyLimit(r)
		multipartBody := strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data")
		if !multipartBody {
			// An ordinary form's query string is text the handler reads too, so
			// it counts towards the same cap as the body.
			limit -= int64(len(r.URL.RawQuery))
		}
		var err error
		if limit < 0 {
			err = errFormTextTooLarge
		} else if r.Body = http.MaxBytesReader(w, r.Body, limit); multipartBody {
			err = parseCappedMultipart(r)
		} else {
			err = r.ParseForm()
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) && limit == maxRequestBodyBytes {
				a.respondError(w, r, http.StatusRequestEntityTooLarge, a.uploadTooLargeMessage(r), err)
			} else if errors.As(err, &maxErr) || errors.Is(err, errFormTextTooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
				a.respondError(w, r, http.StatusRequestEntityTooLarge, "The submitted form is too large.", err)
			} else {
				a.respondError(w, r, http.StatusBadRequest, "The submitted form could not be read.", err)
			}
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if !a.auth.CheckCSRF(r) {
			a.respondError(w, r, http.StatusForbidden, "Your form session expired. Refresh the page and try again.", nil)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/requests/") && pathID(r) > 0 {
			if _, ok := a.loadViewableRequest(w, r); !ok {
				return
			}
		}
		fn(w, r)
	}
}
