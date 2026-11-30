package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// JOB-04 (ruling R5-13): start-up refuses a backup folder inside the
// attachment folder, the reverse, or the two being one folder, with a
// sentence naming both settings. A backup inside the attachments copied
// itself into itself until "file name too long", so no backup was ever made.
func TestR5Backup5EnsureDirsRefusesNestedBackupAndAttachmentFolders(t *testing.T) {
	root := t.TempDir()
	linked := filepath.Join(root, "linked", "attachments")
	if err := os.MkdirAll(linked, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "uploads-link")
	if err := os.Symlink(linked, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, attachments, backups string }{
		{"backups inside attachments", filepath.Join(root, "a", "attachments"), filepath.Join(root, "a", "attachments", "backups")},
		{"attachments inside backups", filepath.Join(root, "b", "backups", "attachments"), filepath.Join(root, "b", "backups")},
		{"one folder", filepath.Join(root, "c", "store"), filepath.Join(root, "c", "store") + string(os.PathSeparator)},
		{"backups inside attachments through a link", link, filepath.Join(linked, "backups")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{DBPath: filepath.Join(root, "db", "fervid.db"), AttachmentDir: tc.attachments, BackupDir: tc.backups}
			err := cfg.EnsureDirs()
			if err == nil {
				t.Fatalf("attachments %s and backups %s were accepted", tc.attachments, tc.backups)
			}
			for _, want := range []string{"FERVID_BACKUP_DIR", "FERVID_ATTACHMENT_DIR", "Use two separate folders."} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("refusal %q does not contain %q", err, want)
				}
			}
			if first := err.Error()[:1]; first != strings.ToUpper(first) {
				t.Fatalf("refusal %q is not a sentence", err)
			}
		})
	}
}

// Positive control: sibling folders, including one whose name starts with
// the other's ("attachments" and "attachments-backups"), are accepted.
func TestR5Backup5EnsureDirsAcceptsSeparateFolders(t *testing.T) {
	root := t.TempDir()
	for _, cfg := range []Config{
		{DBPath: filepath.Join(root, "data", "fervid.db"), AttachmentDir: filepath.Join(root, "data", "attachments"), BackupDir: filepath.Join(root, "data", "backups")},
		{DBPath: filepath.Join(root, "data", "fervid.db"), AttachmentDir: filepath.Join(root, "data", "attachments"), BackupDir: filepath.Join(root, "data", "attachments-backups")},
	} {
		if err := cfg.EnsureDirs(); err != nil {
			t.Fatalf("attachments %s and backups %s: %v", cfg.AttachmentDir, cfg.BackupDir, err)
		}
	}
}

// A refused start creates nothing: the overlap is found before any folder
// is made, including through a link to a folder whose children do not exist
// yet (the nearest existing parent is resolved).
func TestR5Backup5EnsureDirsRefusalCreatesNothing(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, attachments, backups string }{
		{"plain", filepath.Join(root, "data", "attachments"), filepath.Join(root, "data", "attachments", "backups")},
		{"through a link to a new folder", filepath.Join(link, "attachments"), filepath.Join(real, "attachments", "backups")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{DBPath: filepath.Join(root, "db", "fervid.db"), AttachmentDir: tc.attachments, BackupDir: tc.backups}
			if err := cfg.EnsureDirs(); err == nil || !strings.Contains(err.Error(), "Use two separate folders.") {
				t.Fatalf("attachments %s and backups %s: %v, want the overlap refusal", tc.attachments, tc.backups, err)
			}
			for _, dir := range []string{root, real} {
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if name := entry.Name(); name != "real" && name != "link" {
						t.Fatalf("the refused start created %s", filepath.Join(dir, name))
					}
				}
			}
		})
	}
}

// On a case-insensitive disk (macOS's default), data/Attachments/backups is
// inside data/attachments. Skipped on a case-sensitive disk, where they are
// different folders.
func TestR5Backup5EnsureDirsRefusesNestingThatDiffersOnlyInCase(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "data", "attachments")
	if err := os.MkdirAll(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "data", "ATTACHMENTS")); err != nil {
		t.Skip("the temporary folder is on a case-sensitive disk")
	}
	cfg := Config{DBPath: filepath.Join(root, "data", "fervid.db"), AttachmentDir: attachments, BackupDir: filepath.Join(root, "data", "Attachments", "backups")}
	if err := cfg.EnsureDirs(); err == nil || !strings.Contains(err.Error(), "Use two separate folders.") {
		t.Fatalf("backups %s inside attachments %s on a case-insensitive disk: %v, want the overlap refusal", cfg.BackupDir, attachments, err)
	}
	if _, err := os.Stat(filepath.Join(attachments, "backups")); !os.IsNotExist(err) {
		t.Fatalf("the refused start created the backup folder inside the attachments: %v", err)
	}
}
