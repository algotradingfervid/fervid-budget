# Fervid Budget Operations

## Data Locations

The app stores business data in SQLite and payment files on disk. The paths below are relative to the working directory, and so is `web/static` (the CSS and JavaScript served under `/static/`), so start the server from the repository root or from a release directory with the same layout.

- Database: `FERVID_DB`, default `data/fervid.db`
- Attachments: `FERVID_ATTACHMENT_DIR`, default `data/attachments`
- Backups: `FERVID_BACKUP_DIR`, default `data/backups`. It must not be inside the attachment folder, nor the attachment folder inside it (every backup copies the attachments, so it would copy itself); the server refuses to start if they overlap.
- Help videos: `FERVID_TUTORIALS_DIR`, default `data/tutorials`. Read only; see [Help videos](#help-videos).
- Daily backup hour: `FERVID_BACKUP_HOUR`, local hour 0-23, default `2`
- Retention: `FERVID_BACKUP_KEEP_DAYS`, default `30`; `FERVID_BACKUP_KEEP_MONTHS`, default `12`

## Server Settings

The full list of security-related settings is in `docs/SECURITY-DEPLOYMENT.md`.

- `TZ=Asia/Kolkata` **must** be set in each site's environment file. Dates the app shows, numbers and checks ("today", the month, the financial year) follow the server's local zone. At start-up the server logs `local time zone is not India Standard Time` if it is not set.

These decide how sign-in is limited (decision 22):

- `FERVID_TRUSTED_PROXIES`: comma-separated proxy IPs or narrow CIDRs whose `X-Forwarded-For` header is believed. Production runs behind Caddy on the same host, so it **must** be set to `127.0.0.1`. Without it every visitor appears to come from Caddy's address: they share one sign-in allowance and the audit log shows Caddy's address. The server logs a warning the first time a proxied request arrives while it is unset.
- `FERVID_LOGIN_LIMIT_PER_IP`: wrong passwords allowed from one client address in 15 minutes before browsers there that have never signed in are stopped, default `30`. Ten times this is the cap on all posts to `/login` and its sub-pages per address per minute.
- `FERVID_LOGIN_LIMIT_PER_ACCOUNT`: wrong passwords allowed for one account in 15 minutes before new devices are stopped for it, default `10`. A device that has signed in to the account before is never stopped by it; it is stopped only after this many wrong passwords of its own.
- `FERVID_LOGIN_LIMIT_GLOBAL`: wrong passwords per minute across the company that raise the sign-in alarm (a log warning and a "Sign-in alarm" audit line), default `300`. It never refuses anyone. It also caps password-reset posts from all clients per minute.

Successful sign-ins never count. A wrong password never locks the account itself, and every failure gets the same "Invalid email or password". A refusal is the sign-in page with a sentence saying why and how long to wait, and is audited as "Sign-in refused" (at most one line per address and reason a minute) with the client address. All limits must be whole numbers above zero; anything else (zero, negative, text) falls back to the default, so a typo cannot switch a limit off. Leave them at the defaults in production. The Playwright suites (`playwright.config.ts`, `playwright.audit.config.ts`, which `scripts/run-audit.sh` uses) set all three to `100000` because every test signs in from `127.0.0.1`. A local server that the manual capture run (`tests/manual/playwright.manual.config.ts`) points at needs the same settings if the run hits "Too many".

## Help videos

The **Help videos** page (`/help/tutorials`, in the sidebar's Help group for every signed-in user) plays the tutorial videos from `FERVID_TUTORIALS_DIR`. Each video is four files sharing one name, `NN-slug.mp4`, `.vtt` (captions), `.jpg` (poster) and `.json` (title, summary, chapters). The server only reads the folder; only names of that shape are served, to signed-in users. A missing or empty folder shows "No help videos yet", and a `.json` that cannot be read is skipped and logged as `setup video skipped`.

The page shows two series, in this order: **Using DOSA day to day** (videos `21`–`39`) and **Setting up DOSA for a new company** (`01`–`19`). A `.json` may name its series with `"series": "using"` or `"series": "setup"`; without it, or with any other value (the first videos carry a free-text title there), the number decides, and `20` or `40` and above count as setup. A series heading shows only when it has videos, previous and next stay within a series, and the setup checklist belongs to the setup series.

The videos (about 130 MB) are not in git and `deploy.sh` does not ship them. Copy them from a checkout that has `output/tutorials/videos/` with:

```text
scripts/ops/sync-tutorials.sh --dry-run deploy@server <folder>   # shows what would change
scripts/ops/sync-tutorials.sh deploy@server <folder>
```

It copies only the `NN-*.mp4/.vtt/.jpg/.json` files of both series (never `stems/`) and removes `NN-*` files the checkout no longer has; nothing else in the folder is touched. Run it again whenever the videos change; no restart is needed.

The folder must be writable by the account that copies the videos and readable by the service account. Use one outside the server's private `data` folder, and set `FERVID_TUTORIALS_DIR` to it in that site's environment file. The two sites on the server each have their own folder:

- **Production** (`fervid-budget.service`, runs as `fervid`): for example `/opt/fervid-budget/tutorials`, readable by `fervid`. Set it in `/etc/fervid-budget.env`.
- **QA** (`fervid-budget-qa.service`, runs as `fervid-qa`): `/opt/fervid-budget-qa/tutorials`, readable by `fervid-qa`, set in `/etc/fervid-budget-qa.env`. QA's unit has `ProtectSystem=strict`, so the folder is read-only to the service. That is fine: the server only ever reads it. The QA folder is owned by root, so `sync-tutorials.sh`, which refuses `root@`, cannot copy into it as it stands; copy as root with the same `NN-*` filters, or give the folder to a non-root account first.

A wrong folder does not show an error on the page: a missing or unreadable folder shows "No help videos yet", like an empty one. At start-up the server logs `setup videos folder cannot be read` with the `FERVID_TUTORIALS_DIR` value and the error when the folder is set but missing or unreadable, so check the service log (`journalctl -u <service>`) after changing it.

Each video streams for up to 30 minutes per request (the media route lifts the server's 2-minute write timeout for itself). Caddy's `reverse_proxy` sets no read or write timeout by default, and `encode` does not compress `video/mp4` by default, so Range requests (seeking) pass through; neither needs a change. If a proxy in front sets a response timeout, allow at least as long.

## Seeding

Start the server once with `--seed` (`make seed` locally) when a new environment needs starter data. `store.Seed` creates the admin account from `FERVID_ADMIN_EMAIL` / `FERVID_ADMIN_PASSWORD` if it does not exist, then creates sample projects, heads, and June 2026 budgets only when projects, heads, and budgets are all empty. The server then keeps serving as usual.

Without `--seed`, a database with no users at all still gets its first admin from the same two settings; nothing else is created.

If any setup data already exists, sample data is skipped and the existing records are left untouched.

## Backup

There are three ways to take a backup: the **Backups** screen (**Create Backup**, needs `backup:create`), the command `server --backup` (`make backup` locally; it makes one backup, prunes, and exits), and the automatic daily backup described below. All use `store.Backup` / `store.CreateBackup` with the configured database, attachment and backup paths. Each run creates a timestamped folder:

```text
data/backups/backup-YYYYMMDD-HHMMSS/
  fervid.db
  attachments/
  manifest.json
```

The database copy is created with SQLite `VACUUM INTO`, which gives a consistent copy while the app is running. Attachments are copied into the same backup folder so the database rows and uploaded files travel together.

The running server takes one backup a day by itself (`store.DailyBackup`, started in serve mode beside the reminder scheduler). It checks every ten minutes and, once the local clock has passed `FERVID_BACKUP_HOUR`, makes the day's backup unless one stamped between that hour and now already exists, so restarts and manual backups never cause a second one. The check and the backup run under a lock on `.daily-backup.lock` in the backup folder, so two server processes on one backup folder (an old and a new release overlapping during a swap) make one backup between them; the other logs `daily backup skipped: another process is making it` and finds the finished backup on its next tick. The lock is an `flock` that the system releases when its holder exits, however it exits, so the file left behind by a crashed server never blocks backups; leave it in place. Keep the backup folder on a local disk, where `flock` is honoured. Each run is logged (`daily backup created` / `daily backup failed`) and prunes with the rules below. A backup folder stamped in the future (a clock that ran ahead, or a folder copied from a host whose time is ahead) does not count as today's backup; it is logged as a warning and kept. `--backup` still makes a one-off backup and exits.

## Copying a backup off the server

The app has no download button for backups: a backup is the whole database and every attachment, so it leaves the server only through the operator. Backups that stay on the application server are lost with it, so take a copy off it regularly.

**What is in it.** `fervid.db` holds every user's password hash, vendors' bank account details and all request and payment history; `attachments/` holds every uploaded bill and receipt. Treat a copy like the live database: store it encrypted (an encrypted disk or volume, or encrypted with `age`/`gpg` as below), never in plain form on a laptop, shared drive or email, and delete copies you no longer need.

**Where they are.** Each server keeps its backups in its own folder, owned by the service account with mode `0700`, so reading them needs `sudo` on the server:

- Production (`fervid-budget.service`, runs as `fervid`): `/opt/fervid-budget/data/backups/`
- QA (`fervid-budget-qa.service`, runs as `fervid-qa`): `/opt/fervid-budget-qa/data/backups/`

Below, `<user>@<host>` is an admin account on that server with `sudo`; the examples use the production folder, so use the QA one for QA. Find the newest backup (names sort by time):

```sh
ssh <user>@<host> 'sudo ls -1 /opt/fervid-budget/data/backups | grep "^backup-" | tail -n 1'
# e.g. backup-20261201-020004
```

Copy it, encrypted before it touches your disk (`age` here; `gpg --encrypt -r <key>` works the same way):

```sh
B=backup-20261201-020004
ssh <user>@<host> "sudo tar -C /opt/fervid-budget/data/backups -czf - $B" \
  | age -r <age-public-key> > "$B.tar.gz.age"
# later: age -d -i <key-file> "$B.tar.gz.age" | tar -xzf -
```

Or, into a folder that is already on an encrypted volume, with `rsync` (needs `rsync` on both ends and `sudo` allowed for it on the server):

```sh
rsync -a --rsync-path="sudo rsync" \
  <user>@<host>:/opt/fervid-budget/data/backups/$B/ /Volumes/<encrypted-volume>/$B/
```

`scp` cannot read the folder as an ordinary user; use one of the two above. Copy the whole folder: a restore refuses a folder whose `attachments/` is missing or incomplete. Check the copy has `fervid.db`, `attachments/` and `manifest.json`.

**Recommended: a nightly encrypted off-site copy.** Rather than relying on someone remembering, have the server push each night's backup to storage elsewhere (another provider's object storage, or a second server), encrypted on the server before it leaves. Outline with `restic` (encrypts and de-duplicates by default; `rclone` with a `crypt` remote is the alternative):

1. Install `restic` on the server. Create a repository on the off-site storage (`restic -r <repo> init`, for example `s3:<endpoint>/<bucket>/fervid-prod` or `sftp:<user>@<backup-host>:/srv/fervid-prod`). Keep its password in a root-owned file, mode `0600` (for example `/etc/fervid-restic.pass`), and keep a second copy of that password offline: without it the copies cannot be read.
2. Add a root systemd timer that runs after the daily backup (it starts at `FERVID_BACKUP_HOUR`, default 02:00; run the copy at about 03:30). It backs up the newest `backup-*` folder and applies the same retention as the server:

   ```sh
   B=$(ls -1d /opt/fervid-budget/data/backups/backup-* | tail -n 1)
   restic -r <repo> --password-file /etc/fervid-restic.pass backup "$B"
   restic -r <repo> --password-file /etc/fervid-restic.pass forget --keep-daily 30 --keep-monthly 12 --prune
   ```

   With `rclone`, the equivalent is `rclone copy "$B" <crypt-remote>:fervid-prod/$(basename "$B")` against a `crypt` remote, plus a periodic `rclone delete --min-age 30d` (keep monthly copies by hand or with a second remote).
3. Have the timer's failure reach someone (for example `OnFailure=` to a unit that alerts), and check its log weekly.
4. Once a month, restore the latest copy to a scratch folder (`restic restore latest --target <dir>`) and do the test restore described under Retention. A copy that has never been restored is not yet a backup.

Do the same for QA with its own folder and its own repository, if QA data needs keeping.

## Restore

Stop the app before restoring. Then run the server binary once with `--restore <backup folder>` and the same `FERVID_*` settings as the service; it calls `store.Restore` with the configured live paths and exits. The restore refuses to start while the database is open anywhere else, such as a server still running, because that server would keep writing to the replaced file and every later write would be lost. The Backups page shows the exact command, with the running server's own binary path and absolute database, attachment and backup paths, so it works from any folder. The restore creates no folders and refuses (`Restore refused: there is no database at ...`) when `FERVID_DB` names no database: a relative path read from the wrong folder would otherwise restore beside it and leave the live database as it was. On a new server with no database yet, add `--new-database`: the restore then creates the database and attachment folders, and it refuses if a database is already there. The helper stages the database and attachment directory first, then swaps them into place. Any `-wal` and `-shm` files beside the live database belong to the database being replaced and are moved aside with it; otherwise SQLite would replay the old WAL — after an unclean stop, most of the live data — over the restored file.

The restore refuses, before anything live is changed, a backup folder with no `attachments/` folder, or one where a stored attachment has no file in its `attachments/` copy, because restoring it would lose those files. It prints `Restore refused: ...` and exits with status 1. Copy the whole backup folder and try again.

It also refuses, before anything is touched, a backup made by a newer build (its schema version is above the newest this build knows), for example the newest daily backup after a release was rolled back. This build could not start on it. Restore it with the newer build, or restore a backup taken before that build was deployed. A backup whose `fervid.db` has no schema (an empty file, or not a Fervid Budget database) is refused the same way. The check reads the database file's header only, so it never writes to the backup, even in a read-only folder.

The replaced database (with any `-wal` and `-shm` files) and attachment folder are not deleted. They are kept beside the live paths as `fervid.db.restore-old-<stamp>` and `attachments.restore-old-<stamp>`, and the restore prints their absolute paths. If the wrong backup was restored, stop the app, move them back into place and start it again. Once the restored data is checked, delete them: they hold a full copy of the data and count against disk space. A later restore never overwrites an earlier kept copy.

Email that was queued or being sent when the backup was taken is not sent again by itself: the restore marks it failed, so it is listed under failed emails on the Notifications screen to retry or dismiss.

After restore:

1. Start the app.
2. Run a quick smoke test: login, open the dashboard, and view a payment with an attachment.
3. Record the operator, backup folder, and reason in the deployment notes.

## Retention

`store.PruneBackups` keeps every backup younger than `FERVID_BACKUP_KEEP_DAYS` plus the newest backup of each of the previous `FERVID_BACKUP_KEEP_MONTHS` calendar months, and removes the other `backup-*` folders. A backup's age is the timestamp in its folder name (a folder without one falls back to its modification time). A backup stamped after the current time is kept, because the clock itself may be wrong (it may have jumped back), but it never counts as a month's backup; remove it by hand once the clock is confirmed right. It runs after every manual and daily backup. Periodically test restore into a temporary directory (point `FERVID_DB` and `FERVID_ATTACHMENT_DIR` there and add `--new-database`).
