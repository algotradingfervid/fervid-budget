package app

// Payment and request attachments: upload, download, and saving an uploaded
// file into the attachment directory.
//
// Every refusal to hand over an attachment is the same 404 (see
// notFoundAttachment). Attachment ids are small sequential numbers, so a
// different answer for "exists but not yours" would let anyone probe which
// files exist.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"fervidbudget/internal/auth"
	"fervidbudget/internal/store"
)

// notFoundAttachment logs why an attachment was refused and answers with the
// one 404 every refusal gets.
func (a *App) notFoundAttachment(w http.ResponseWriter, r *http.Request, reason string, id int64) {
	a.log.WarnContext(r.Context(), "attachment refused",
		"request_id", requestID(r), "attachment_id", id, "reason", reason)
	a.respondError(w, r, http.StatusNotFound, "The requested attachment was not found.", nil)
}

// attachmentUpload adds a file to a payment. Only someone who may read the
// payment may add to it, because a payment's attachments are the evidence
// that it was made. (The store also refuses attachments on a payment linked
// to a request.)
func (a *App) attachmentUpload(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	payment, err := a.st.Payment(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.notFoundAttachment(w, r, "payment not found", id)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	if !a.canReadPayment(r, payment) {
		a.notFoundAttachment(w, r, "payment out of the caller's scope", id)
		return
	}
	attachment, attachmentPath, err := a.stageUploadedAttachment(r)
	if err != nil {
		removeStagedAttachment(a.log, r, attachmentPath)
		a.respondStoreError(w, r, err)
		return
	}
	if attachment == nil {
		a.respondError(w, r, http.StatusBadRequest, "Choose a file to upload.", nil)
		return
	}
	if err := a.st.AddAttachment(r.Context(), auth.CurrentUser(r), id, attachment.OriginalName, attachment.StoredPath, attachment.MimeType, attachment.SizeBytes); err != nil {
		removeStagedAttachment(a.log, r, attachmentPath)
		a.respondStoreError(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/payments/%d", id), http.StatusSeeOther)
}

// attachmentDownload serves a payment's document (a bank advice, a proof of
// payment) to someone who may read that payment.
func (a *App) attachmentDownload(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	att, payment, err := a.st.AttachmentWithPayment(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.notFoundAttachment(w, r, "no such payment attachment", id)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	if !a.canReadPayment(r, payment) {
		a.notFoundAttachment(w, r, "payment out of the caller's scope", id)
		return
	}
	a.serveAttachmentFile(w, r, att.ID, att.StoredPath, att.OriginalName, att.MimeType)
}

// requestAttachmentDownload serves a request's own document (the invoice or
// quotation it came in with). Request documents are a separate table with
// their own ids, so this route is separate from /attachments/{id}. The
// document must belong to the request in the path, and the caller must be
// able to view that request (store.CanViewRequest).
func (a *App) requestAttachmentDownload(w http.ResponseWriter, r *http.Request) {
	attachmentID := parseID(r.PathValue("attachmentID"))
	att, err := a.st.RequestAttachmentByID(r.Context(), attachmentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.notFoundAttachment(w, r, "no such request attachment", attachmentID)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	if att.RequestID != pathID(r) {
		a.notFoundAttachment(w, r, "attachment belongs to another request", attachmentID)
		return
	}
	req, err := a.st.Request(r.Context(), att.RequestID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.notFoundAttachment(w, r, "no such request", attachmentID)
			return
		}
		a.respondStoreError(w, r, err)
		return
	}
	// The request page's own rule (request:view and the scope): the route
	// checks only attachment:view, which a role may hold without
	// request:view (ACC-03).
	if u := auth.CurrentUser(r); !store.CanViewRequest(a.auth.Permissions(u), u.ID, req) {
		a.notFoundAttachment(w, r, "request out of the caller's view", attachmentID)
		return
	}
	a.serveAttachmentFile(w, r, att.ID, att.StoredPath, att.OriginalName, att.MimeType)
}

// serveAttachmentFile streams a stored attachment as a download named
// originalName. It is shared by both download routes. It refuses (404) any
// stored path outside the attachment directory and anything that is not a
// regular file, and opens the file through os.OpenRoot so the path cannot
// escape that directory.
func (a *App) serveAttachmentFile(w http.ResponseWriter, r *http.Request, id int64, storedPath, originalName, mimeType string) {
	root, err := filepath.Abs(a.cfg.AttachmentDir)
	if err != nil {
		a.respondError(w, r, http.StatusInternalServerError, "The attachment could not be opened.", err)
		return
	}
	stored, err := filepath.Abs(storedPath)
	if err != nil || !strings.HasPrefix(stored, root+string(os.PathSeparator)) {
		a.log.WarnContext(r.Context(), "unsafe attachment path rejected", "request_id", requestID(r), "attachment_id", id)
		a.respondError(w, r, http.StatusNotFound, "The requested attachment was not found.", nil)
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		a.notFoundAttachment(w, r, "attachment root unavailable", id)
		return
	}
	defer dir.Close()
	rel, err := filepath.Rel(root, stored)
	if err != nil {
		a.notFoundAttachment(w, r, "unsafe attachment path", id)
		return
	}
	file, err := dir.Open(rel)
	if err != nil {
		a.notFoundAttachment(w, r, "attachment unavailable", id)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		a.notFoundAttachment(w, r, "attachment unavailable", id)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": originalName}))
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	http.ServeContent(w, r, originalName, info.ModTime(), file)
}

// stageUploadedAttachment saves the form's "attachment" file into the
// attachment directory, before the database row that points at it is
// written. It checks the size limit (the admin setting), the real file type
// (from its content, not its name) and the storage quota.
//
// It also checks the uploader's own allowance, userUploadQuota per rolling 24
// hours, so one person cannot fill the shared quota for everyone (R2-12).
//
// It returns the attachment's details and the path of the saved file. When
// no file was sent it returns (nil, "", nil). If the caller's database write
// then fails, it must delete the file with removeStagedAttachment.
//
// The type check and the image re-encode run first, outside uploadMu, so
// one large image does not hold up anyone else's upload; decodeSlots lets at
// most two run at once. From the quota checks to the written file, uploads
// take turns (uploadMu), so two uploads cannot both fit into the last of a
// quota.
func (a *App) stageUploadedAttachment(r *http.Request) (*store.AttachmentInput, string, error) {
	file, header, err := r.FormFile("attachment")
	if err != nil {
		// No file, or no multipart body to hold one: either way no attachment
		// was sent, which every form that offers one allows.
		if errors.Is(err, http.ErrMissingFile) || errors.Is(err, http.ErrNotMultipart) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("read attachment: %w", err)
	}
	defer file.Close()
	if strings.TrimSpace(header.Filename) == "" {
		return nil, "", nil
	}
	limitMB, err := a.attachmentLimitMB(r)
	if err != nil {
		return nil, "", err
	}
	limit := limitMB << 20
	tooLarge := fmt.Errorf("%w: files must be %d MiB or smaller. Choose the attachment again after correcting it", store.ErrValidation, limitMB)
	// Every upload is counted as refused until its file is checked, so
	// parallel uploads cannot all start before any of them is counted, and
	// one cut short (the client gone) still counts. A file that passes, or
	// is refused cheaply, is then taken off the count (costlyUploadRefusal).
	userID := auth.CurrentUser(r).ID
	release, ok := a.refusedUploads.reserve(userID, time.Now())
	if !ok {
		return nil, "", fmt.Errorf("%w: %d of your attachments were refused in the last hour after taking too long to check, so no more can be checked for now. Try again in an hour, or attach a smaller copy of the file (for example Print → Save as PDF)", store.ErrValidation, refusedUploadLimit)
	}
	if header.Size > limit {
		release()
		return nil, "", tooLarge
	}
	started := time.Now()
	mimeType, content, size, err := checkAndEncodeAttachment(r, file, header.Filename)
	if err != nil {
		if !costlyUploadRefusal(err, time.Since(started)) {
			release()
			return nil, "", err
		}
		switch left := refusedUploadLimit - a.refusedUploads.count(userID, time.Now()); {
		case left <= 0:
			return nil, "", fmt.Errorf("%w. No more files like this can be checked in this hour, so uploads wait until the hour is up", err)
		case left <= refusedUploadLimit-refusedUploadWarnAt:
			return nil, "", fmt.Errorf("%w. You can send %d more files like this in this hour; after that, uploads wait until the hour is up", err, left)
		}
		return nil, "", err
	}
	release()
	// A re-encoded image can differ in size from the upload, so the limit is
	// checked on the size that would be stored.
	if size > limit {
		return nil, "", tooLarge
	}
	a.uploadMu.Lock()
	defer a.uploadMu.Unlock()
	uploaded, err := a.st.RecentUploadBytes(r.Context(), auth.CurrentUser(r).ID)
	if err != nil {
		return nil, "", fmt.Errorf("read recent uploads: %w", err)
	}
	if err := checkUserUploadQuota(uploaded, size); err != nil {
		return nil, "", err
	}
	quota := a.cfg.AttachmentQuotaBytes
	if quota <= 0 {
		quota = 1 << 30
	}
	used, err := attachmentDirUsage(a.cfg.AttachmentDir, quota)
	if err != nil || size > quota-used {
		return nil, "", fmt.Errorf("%w: attachment storage is full (the limit for everyone together is %d MiB). Contact an administrator", store.ErrValidation, quota>>20)
	}
	if used+size >= quota*8/10 && !a.uploadQuotaWarned {
		a.uploadQuotaWarned = true
		a.log.WarnContext(r.Context(), "attachment storage above 80 percent", "used_bytes", used, "quota_bytes", quota)
	}
	// The user's filename is kept in the database only. On disk the file gets
	// a unique random name (created with mode 0600), which also avoids names
	// too long for the filesystem.
	out, err := os.CreateTemp(a.cfg.AttachmentDir, "attachment-*")
	if err != nil {
		return nil, "", fmt.Errorf("create attachment: %w", err)
	}
	stored := out.Name()
	written, copyErr := io.Copy(out, io.LimitReader(content, size))
	cerr := out.Close()
	if copyErr == nil && written != size {
		copyErr = fmt.Errorf("wrote %d of %d bytes", written, size)
	}
	if copyErr == nil {
		copyErr = cerr
	}
	if copyErr != nil {
		if removeErr := os.Remove(stored); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			a.log.ErrorContext(r.Context(), "attachment cleanup failed", "request_id", requestID(r), "path", stored, "error", removeErr)
		}
		return nil, "", fmt.Errorf("store attachment: %w", copyErr)
	}
	return &store.AttachmentInput{
		OriginalName: attachmentName(header.Filename),
		StoredPath:   stored,
		MimeType:     mimeType,
		SizeBytes:    size,
	}, stored, nil
}

// maxAttachmentNameRunes is the longest attachment name kept, in characters.
const maxAttachmentNameRunes = 255

// attachmentName is the name an upload is stored and downloaded under
// (R3-15): the base of the posted filename without bidi controls, which can
// make "‮gnp.exe.png" read as "png.exe.png", cut to 255 characters with its
// extension kept. A name with nothing left becomes "attachment".
func attachmentName(posted string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, filepath.Base(posted))
	if runes := []rune(name); len(runes) > maxAttachmentNameRunes {
		ext := []rune(filepath.Ext(name))
		if len(ext) >= maxAttachmentNameRunes {
			ext = nil
		}
		name = string(runes[:maxAttachmentNameRunes-len(ext)]) + string(ext)
	}
	if name == "" {
		return "attachment"
	}
	return name
}

// decodeSlots bounds how many uploads are type-checked and re-encoded at
// once. Each decodes the whole image once, up to 50 megapixels, so at most two
// such images are held in memory at a time across the process. An upload that
// finds both slots taken waits for one, until its request is cancelled.
var decodeSlots = make(chan struct{}, 2)

// checkAndEncodeAttachment checks an upload's real type
// (validatedAttachmentType) and prepares what will be stored
// (storedContent), holding one of the decodeSlots while it does.
func checkAndEncodeAttachment(r *http.Request, file io.ReadSeeker, filename string) (string, io.Reader, int64, error) {
	select {
	case decodeSlots <- struct{}{}:
	case <-r.Context().Done():
		return "", nil, 0, r.Context().Err()
	}
	defer func() { <-decodeSlots }()
	mimeType, img, err := validatedAttachmentType(r.Context(), file, filename)
	if err != nil {
		return "", nil, 0, err
	}
	content, size, err := storedContent(file, mimeType, img)
	if err != nil {
		return "", nil, 0, fmt.Errorf("prepare attachment: %w", err)
	}
	return mimeType, content, size, nil
}

// refusedUploadLimit is how many of one person's uploads may be refused as
// costly (costlyUploadRefusal) in any hour (R3-11). After that their uploads
// are refused before any checking, so repeating a file that is costly to
// check and then refused cannot tie up the server. From refusedUploadWarnAt
// such refusals on, each refusal says how many are left.
const (
	refusedUploadLimit  = 20
	refusedUploadWarnAt = 15
)

// costlyUploadCheck is how long checking a refused file may take before the
// refusal counts towards refusedUploadLimit.
const costlyUploadCheck = time.Second

// costlyUploadRefusal reports whether a refused upload, whose check took
// took, counts towards refusedUploadLimit (V-adm-10): one cut short (err is
// the request's context error), one that ran into a checkPDF bound
// (costlyRefusal), or one whose check took costlyUploadCheck or more. An
// ordinary refusal (a wrong, damaged, empty or password-protected file) is
// checked in milliseconds and does not count, so a person retrying a file
// they cannot fix never locks themselves out. Counting is not reset by a
// file that passes: that would let one small valid file between costly ones
// clear the count.
func costlyUploadRefusal(err error, took time.Duration) bool {
	var bound costlyRefusal
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &bound) || took >= costlyUploadCheck
}

// refusedUploadLog holds, per user, the times of their refused uploads in
// the last hour. It is kept in memory: a restart forgets it, which only gives
// back an hour's allowance. It is safe for concurrent use.
type refusedUploadLog struct {
	mu    sync.Mutex
	times map[int64][]time.Time
}

// recent drops userID's refusals older than an hour and returns the rest.
// The caller holds l.mu.
func (l *refusedUploadLog) recent(userID int64, now time.Time) []time.Time {
	kept := l.times[userID][:0]
	for _, t := range l.times[userID] {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.times, userID)
		return nil
	}
	l.times[userID] = kept
	return kept
}

// count is how many of userID's uploads are counted as refused in the hour
// before now, including those still being checked.
func (l *refusedUploadLog) count(userID int64, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(userID, now))
}

// reserve checks and records together, under one lock, an upload by userID
// at now as refused. ok is false, and nothing is recorded, when userID already
// has refusedUploadLimit refusals in the hour before now. Calling release
// takes the record back, for an upload whose file passed the checks.
func (l *refusedUploadLog) reserve(userID int64, now time.Time) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.recent(userID, now)) >= refusedUploadLimit {
		return nil, false
	}
	if l.times == nil {
		l.times = make(map[int64][]time.Time)
	}
	l.times[userID] = append(l.times[userID], now)
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		times := l.times[userID]
		for i, t := range times {
			if t.Equal(now) {
				l.times[userID] = append(times[:i], times[i+1:]...)
				return
			}
		}
	}, true
}

// userUploadQuota is how many bytes of attachments one person may upload in
// any 24 hours (R2-12).
const userUploadQuota int64 = 200 << 20

// checkUserUploadQuota refuses, with a sentence giving the limit, a file of
// size bytes from someone who has already uploaded uploaded bytes in the last
// 24 hours, when together they pass userUploadQuota.
func checkUserUploadQuota(uploaded, size int64) error {
	if size > userUploadQuota-uploaded {
		return fmt.Errorf("%w: you can upload up to %d MiB of attachments in any 24 hours, and this file would take you past that. Try again later, or ask an administrator", store.ErrValidation, userUploadQuota>>20)
	}
	return nil
}

// attachmentDirUsage adds up the size of every file under dir. It stops with
// an error as soon as the total would pass quota, or when it finds anything
// other than a regular file or directory.
func attachmentDirUsage(dir string, quota int64) (int64, error) {
	var used int64
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("attachment directory contains a non-regular file")
		}
		if info.Size() > quota-used {
			return errors.New("attachment storage quota reached")
		}
		used += info.Size()
		return nil
	})
	return used, err
}
