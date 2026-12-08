# Upgrade, back up and uninstall

- [What is in data/](#what-is-in-data)
- [Back up](#back-up)
- [Versioning](#versioning)
- [Upgrade](#upgrade)
- [Roll back to an older build](#roll-back-to-an-older-build)
- [Restoring an older backup](#restoring-an-older-backup)
- [Configuration keys from older builds](#configuration-keys-from-older-builds)
- [Uninstall](#uninstall)

## What is in data/

| Path | Holds | Back it up? |
| --- | --- | --- |
| `subsyncd.db`, `subsyncd.db-wal`, `subsyncd.db-shm` | The SQLite database: indexed media, searches and their schedules, installed subtitles, rejections, provider limits, 30 days of history, and each instance's webhook token. | Yes. This is the state that matters. |
| `lapse-cache/` | LAPSE speech-timing profiles and embedded subtitle-track timings. | Optional. Without it, the next timing check of each file decodes its audio, or reads its embedded subtitle track, again. |
| `pack-cache/` | Season packs kept for later episodes (24 hours by default). | Optional. Missing entries are dropped and downloaded again when needed. |
| `subsyncd.lock` | The lock that lets only one process change the state. | No. Never delete it while subsyncd runs. |
| `subsyncd.sock` | The control socket the CLI uses. | No. |

The database holds the webhook tokens, so a backup is a credential: keep it as private as `config/config.yaml`. Subtitle files live beside your media; back them up with your media library.

## Back up

The database runs in WAL mode: recent changes sit in `subsyncd.db-wal` until SQLite folds them in. Copying the files while subsyncd writes can give an inconsistent copy. Either stop subsyncd first:

```bash
docker compose stop subsyncd
# Copy data/ (at least subsyncd.db and its -wal and -shm files), config/ and .env.
docker compose start subsyncd
```

Or, without stopping it, take a consistent copy with SQLite's backup command on the host (needs the `sqlite3` tool and read access to `data/`):

```bash
sqlite3 data/subsyncd.db ".backup 'subsyncd-backup.db'"
```

To restore such a copy, stop subsyncd, put it in place as `data/subsyncd.db`, delete `data/subsyncd.db-wal` and `data/subsyncd.db-shm`, and start subsyncd.

Take a backup right before every upgrade. It is the only way back to the older build.

## Versioning

Releases are numbered `MAJOR.MINOR.PATCH` from 1.0.0 on:

- A **major** release (2.0.0) may remove or rename configuration keys, commands or their flags, webhook paths or fields of the `--json` output, or drop support for a Sonarr, Radarr or Silo API version. Its release notes list what to change.
- A **minor** release (1.3.0) adds features. A configuration that worked keeps working.
- A **patch** release (1.2.4) fixes bugs.

Any release may upgrade the database, because some fixes need a migration. The [release notes](https://github.com/tomislav/subsyncd/releases) say when one does; back up before every upgrade anyway.

Image tags on `ghcr.io/tomislav/subsyncd`:

| Tag | Points to |
| --- | --- |
| `latest` | The newest release. The Compose file uses it. |
| `1` | The newest 1.x release: features and fixes, no major upgrade. |
| `1.2` | The newest 1.2.x release: fixes only. |
| `1.2.3` | Exactly that release. |
| `1.3.0-rc.1` | A release candidate, for testing. It never moves `latest`, `1` or `1.3`. |
| `edge` | The newest unreleased build of `main`. For testing only; it may migrate the database ahead of any release. |
| `sha-COMMIT` | Exactly one build, of a release or of `main`. |

## Upgrade

The Compose file uses `ghcr.io/tomislav/subsyncd:latest`, the newest release. The [release notes](https://github.com/tomislav/subsyncd/releases) list the changes and say when a release upgrades the database.

```bash
docker compose stop subsyncd
# Back up data/, config/ and .env.
docker compose pull
docker compose up -d
docker compose exec subsyncd subsyncd doctor
```

- A newer build may upgrade the database on its first start. Migrations are forward-only: an older build cannot open the upgraded database.
- A build whose LAPSE update can change timing results checks candidates again that the old LAPSE rejected, including files whose synchronized result was too short or ran past the end. Your own rejections, and rejections for wrong language or a downloaded file that was already too short or invalid, stay. Expect more downloads and LAPSE runs for a while after such an upgrade. The upgrade to LAPSE 2.3.0 also re-checks, once, candidates rejected earlier for being too short or invalid. The upgrade to LAPSE 2.3.1 also reads some media files in full once more, for videos whose saved speech profile an older LAPSE built from only part of the file. The upgrade to LAPSE 2.3.2 keeps the rejection baseline, so it re-checks nothing; from then on, a candidate with too few lines of dialogue to synchronize is rejected once (`lapse_too_few_cues`) instead of being downloaded and tried again on every search. The upgrade to LAPSE 2.5.1 moves the rejection baseline, because its synchronization finds cuts and drift that 2.3.2 missed, so candidates the old LAPSE rejected are tried again once. It also starts a new speech cache, because 2.5.1 decodes audio differently: the first check of each file after the upgrade reads the whole file again, and the old cache entries are removed after `lapse_cache.ttl`. The upgrade to LAPSE 2.6.0 does both again: it moves the rejection baseline, because it no longer shifts speech after a gap in the audio earlier, leaves a subtitle that already fits where it is, and ignores sound effects that run over two lines; and it starts a new speech cache, because the gap fix changes the saved speech profile and drawings in a video's own ASS subtitle track no longer count as lines, so each file is read in full once more. To see whether an upgrade does this, compare the `rejection baseline` on the `LAPSE:` line of `doctor` before and after: it changes only when the LAPSE update can change timing results.
- The builds with LAPSE 2.3.1 and 2.3.2 need an x86-64-v3 CPU (AVX2) on amd64 hosts. From the build with LAPSE 2.5.1, any x86-64 CPU works again, so a host that had to pin an older build because its CPU lacks AVX2 can upgrade.
- To take only 1.x releases, set `SUBSYNCD_IMAGE_TAG=1` in `.env`. To stay on one build, set it to a version such as `1.0.0` or a `sha-COMMIT` tag. See [Versioning](#versioning).
- Let the container stop fully before starting another process against the same media. The Compose file allows 75 seconds, which covers both fixed 30-second shutdown windows; don't lower `stop_grace_period`.

## Roll back to an older build

An older build refuses a database that a newer build has upgraded, and its error names the unknown migration. Restore the backup taken before the upgrade; never start from an empty data directory, which loses every record of installed subtitles.

Builds from 13 October 2026 on say this in the error. Older builds, including every build you might roll back to before then, give the wrong advice: `serve` says to rebuild from an empty data directory, and `doctor` says to initialize with `serve` or `scan`. Ignore both and restore the backup.

1. `docker compose stop subsyncd`
2. Replace `data/` with the backup you took before the upgrade. Restore `subsyncd.db` together with its own `-wal` and `-shm` files, or delete the newer ones.
3. Set `SUBSYNCD_IMAGE_TAG` in `.env` to the build you ran when you took that backup.
4. Remove configuration keys the older build does not know (for example `install.strip_watermarks` or `rescan_after_changes`). Unknown keys stop startup; `doctor` names them.
5. `docker compose up -d`, then `docker compose exec subsyncd subsyncd doctor`.

## Restoring an older backup

Restoring any backup, for a rollback or after a disk failure, rewinds subsyncd's memory to that moment. The subtitle files on disk stay as they are.

- **Subtitles installed after the backup become yours.** They are on disk but not in the restored database, so subsyncd treats them as subtitles you added: it never upgrades, replaces, rejects or removes them. To hand one back, delete it and run `subsyncd search` for that file and language.
- **Rejections and history** made after the backup are gone. A subtitle you rejected since may come back.
- **Webhook tokens** are the ones in the backup. A managed connection is corrected at the next start; a manual one needs the URL from `webhook-url` again if you rotated the token since.

The closer the backup is to the moment you restore, the less of this applies.

## Configuration keys from older builds

`instances[].webhook_token` is refused at startup: subsyncd generates its webhook tokens itself. Remove the key from every instance. The first start creates a new token for each instance. With `server.webhook_base_url` set, subsyncd updates its connection in Sonarr and Radarr; otherwise enter the new URL from `subsyncd webhook-url --instance NAME --base URL` in each [manual webhook](running.md#manual-webhooks).

## Uninstall

1. **Settle interrupted work.** If subsyncd crashed or was killed recently, start it once and let it run for a minute, so it finishes or undoes any install it was in the middle of.
2. **Stop and remove the container:** `docker compose down`.
3. **Remove the webhook connections** named `subsyncd (...)` (or your manual ones) in each Sonarr and Radarr under **Settings → Connect**. subsyncd never deletes them.
4. **Decide about the subtitles.** Subtitles subsyncd installed are ordinary sidecar files and stay beside your media. There is no command that lists which ones it installed.
5. **Remove hidden leftovers.** With subsyncd stopped, look for its temporary files on the host:

   ```bash
   find /srv/media/movies /srv/media/tv -name '.subsyncd-*'
   ```

   Use your `MOVIES_PATH` and `TV_PATH`. `.subsyncd-stage-*` are unfinished downloads, `.subsyncd-rollback-*` older copies of replaced subtitles, and `.subsyncd-removing-*` subtitles being removed. Once subsyncd is gone for good, you can delete them. Never delete them while it runs.
6. **Delete its files:** the Compose folder's `config/`, `data/` and `.env`. They hold credentials, so delete backups you no longer need too.
7. **Remove the network** (`docker network rm media`) if nothing else uses it.
