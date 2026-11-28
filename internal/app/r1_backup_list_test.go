package app

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// INT-minor: a crashed backup's .tmp folder is not a backup, so the screen
// neither lists it nor offers a restore command for it; finished backups
// still are listed.
func TestR1BackupListHidesTempFolders(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	for _, name := range []string{"backup-20261128-020000.tmp", "backup-20261127-020000"} {
		if err := os.MkdirAll(filepath.Join(s.cfg.BackupDir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	body := s.get("/backups")
	if strings.Contains(body, "backup-20261128-020000.tmp") {
		t.Fatal("the backups screen lists a temp folder")
	}
	if !strings.Contains(body, "backup-20261127-020000") {
		t.Fatal("the backups screen lost a finished backup")
	}
}

// JOB-02 / INT-06: two admins pressing "Back up now" at once both get a
// backup, in distinct folders.
func TestR1BackupTwoParallelBackUpNowBothSucceed(t *testing.T) {
	s := newAppTestServer(t)
	s.loginAdmin()
	form := url.Values{"csrf": {s.csrf()}}.Encode()
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	errs := make([]error, 2)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPost, s.server.URL+"/backups", strings.NewReader(form))
			if err != nil {
				errs[i] = err
				return
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := s.client.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			resp.Body.Close()
			statuses[i] = resp.StatusCode
		}()
	}
	wg.Wait()
	for i := range statuses {
		if errs[i] != nil || statuses[i] != http.StatusSeeOther {
			t.Fatalf("backup %d: status %d, error %v", i, statuses[i], errs[i])
		}
	}
	entries, err := os.ReadDir(s.cfg.BackupDir)
	if err != nil {
		t.Fatal(err)
	}
	var finished int
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "backup-") && !strings.HasSuffix(entry.Name(), ".tmp") {
			finished++
		}
	}
	if finished != 2 {
		t.Fatalf("finished backups = %d, want 2", finished)
	}
}
