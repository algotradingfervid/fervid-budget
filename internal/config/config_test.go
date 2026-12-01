package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndEnvironmentOverrides(t *testing.T) {
	for _, key := range []string{
		"FERVID_ADDR", "FERVID_DB", "FERVID_ATTACHMENT_DIR", "FERVID_BACKUP_DIR", "FERVID_TUTORIALS_DIR",
		"FERVID_SESSION_KEY", "FERVID_SECURE_COOKIES", "FERVID_ADMIN_EMAIL",
		"FERVID_ADMIN_PASSWORD", "FERVID_ADMIN_NAME", "FERVID_BACKUP_KEEP_DAYS",
		"FERVID_BACKUP_KEEP_MONTHS", "FERVID_BACKUP_HOUR",
	} {
		t.Setenv(key, "")
	}
	defaults := Load()
	if defaults.Addr != "127.0.0.1:8080" || defaults.AdminEmail != "admin@fervid.local" || defaults.BackupKeepDays != 30 {
		t.Fatalf("unexpected defaults: %#v", defaults)
	}
	if defaults.BackupKeepMonths != 12 || defaults.BackupHour != 2 {
		t.Fatalf("backup retention/schedule defaults = %d months, hour %d; want 12, 2", defaults.BackupKeepMonths, defaults.BackupHour)
	}
	if defaults.TutorialsDir != filepath.Join("data", "tutorials") {
		t.Fatalf("tutorials folder default = %q, want data/tutorials", defaults.TutorialsDir)
	}
	if defaults.TutorialsDirSet {
		t.Fatal("tutorials folder counted as set when FERVID_TUTORIALS_DIR is unset")
	}
	if len(defaults.SessionKey) != 64 {
		t.Fatalf("generated session key length = %d, want 64", len(defaults.SessionKey))
	}

	t.Setenv("FERVID_ADDR", "127.0.0.1:9999")
	t.Setenv("FERVID_SESSION_KEY", "fixed-session-key")
	t.Setenv("FERVID_SECURE_COOKIES", "true")
	t.Setenv("FERVID_BACKUP_KEEP_DAYS", "14")
	t.Setenv("FERVID_BACKUP_KEEP_MONTHS", "6")
	t.Setenv("FERVID_BACKUP_HOUR", "23")
	t.Setenv("FERVID_TUTORIALS_DIR", "/srv/videos")
	overrides := Load()
	if overrides.TutorialsDir != "/srv/videos" {
		t.Fatalf("tutorials folder override = %q, want /srv/videos", overrides.TutorialsDir)
	}
	if !overrides.TutorialsDirSet {
		t.Fatal("tutorials folder not counted as set when FERVID_TUTORIALS_DIR names one")
	}
	if overrides.BackupKeepMonths != 6 || overrides.BackupHour != 23 {
		t.Fatalf("backup overrides were not loaded: %#v", overrides)
	}
	if overrides.Addr != "127.0.0.1:9999" || overrides.SessionKey != "fixed-session-key" ||
		!overrides.SecureCookies || overrides.BackupKeepDays != 14 {
		t.Fatalf("environment overrides were not loaded: %#v", overrides)
	}

	t.Setenv("FERVID_SECURE_COOKIES", "not-a-bool")
	t.Setenv("FERVID_BACKUP_KEEP_DAYS", "not-a-number")
	t.Setenv("FERVID_BACKUP_HOUR", "24")
	invalid := Load()
	if invalid.BackupHour != 2 {
		t.Fatalf("out-of-range backup hour did not fall back: %d", invalid.BackupHour)
	}
	if !invalid.SecureCookies || invalid.BackupKeepDays != 30 {
		t.Fatalf("invalid environment values did not fall back: %#v", invalid)
	}
}

func TestLoginLimitsDefaultOverrideAndRejectInvalid(t *testing.T) {
	t.Setenv("FERVID_LOGIN_LIMIT_PER_IP", "")
	t.Setenv("FERVID_LOGIN_LIMIT_GLOBAL", "")
	if got := Load(); got.LoginLimitPerIP != 30 || got.LoginLimitGlobal != 300 {
		t.Fatalf("login limit defaults = %d/%d, want 30/300", got.LoginLimitPerIP, got.LoginLimitGlobal)
	}
	t.Setenv("FERVID_LOGIN_LIMIT_PER_ACCOUNT", "")
	if got := Load(); got.LoginLimitPerAccount != 10 {
		t.Fatalf("per-account limit default = %d, want 10", got.LoginLimitPerAccount)
	}
	t.Setenv("FERVID_LOGIN_LIMIT_PER_ACCOUNT", "70")
	if got := Load(); got.LoginLimitPerAccount != 70 {
		t.Fatalf("per-account limit override = %d, want 70", got.LoginLimitPerAccount)
	}
	t.Setenv("FERVID_LOGIN_LIMIT_PER_IP", "5000")
	t.Setenv("FERVID_LOGIN_LIMIT_GLOBAL", "20000")
	if got := Load(); got.LoginLimitPerIP != 5000 || got.LoginLimitGlobal != 20000 {
		t.Fatalf("login limit overrides = %d/%d, want 5000/20000", got.LoginLimitPerIP, got.LoginLimitGlobal)
	}
	for _, bad := range []string{"0", "-1", "lots", "1.5"} {
		t.Setenv("FERVID_LOGIN_LIMIT_PER_IP", bad)
		t.Setenv("FERVID_LOGIN_LIMIT_GLOBAL", bad)
		if got := Load(); got.LoginLimitPerIP != 30 || got.LoginLimitGlobal != 300 {
			t.Fatalf("invalid value %q gave limits %d/%d, want defaults 30/300", bad, got.LoginLimitPerIP, got.LoginLimitGlobal)
		}
	}
}

func TestEnsureDirs(t *testing.T) {
	root := t.TempDir()
	cfg := Config{
		DBPath:        filepath.Join(root, "db", "fervid.db"),
		AttachmentDir: filepath.Join(root, "uploads", "nested"),
		BackupDir:     filepath.Join(root, "backups"),
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Dir(cfg.DBPath), cfg.AttachmentDir, cfg.BackupDir} {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			t.Fatalf("%s was not created as a directory: %v", path, err)
		}
	}
}

func TestEnvironmentHelpers(t *testing.T) {
	t.Setenv("FERVID_TEST_VALUE", "present")
	if got := env("FERVID_TEST_VALUE", "fallback"); got != "present" {
		t.Fatalf("env = %q, want present", got)
	}
	t.Setenv("FERVID_TEST_VALUE", "")
	if got := env("FERVID_TEST_VALUE", "fallback"); got != "fallback" {
		t.Fatalf("empty env = %q, want fallback", got)
	}
}

func TestSMTPPasswordLoadsFromEnvOnly(t *testing.T) {
	t.Setenv("FERVID_SMTP_PASSWORD", "")
	if got := Load().SMTPPassword; got != "" {
		t.Fatalf("default SMTPPassword = %q, want empty", got)
	}
	t.Setenv("FERVID_SMTP_PASSWORD", "env-secret-123")
	if got := Load().SMTPPassword; got != "env-secret-123" {
		t.Fatalf("SMTPPassword = %q, want env-secret-123", got)
	}
}
