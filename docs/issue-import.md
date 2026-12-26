# Issue export and import
Losing `backup.agekey` makes every backup encrypted to it unreadable, including all issues.
Before a failure, an installation administrator can save a separate **plaintext** copy.
```sh
oberth issue export --out copy.jsonl
oberth issue export --upstream origin --out origin.jsonl
oberth backup --print-schedule --export-issues
```
The default filename is `./issues.jsonl`. Use a private directory with hard links. Save all
parts off the cluster. Files can contain sensitive text. The command reads the full backup
stream for issue and closer data. Filtering includes any required global parent milestones.
No matching records means no files. Existing destinations or oversized records stop export.
`oberth backup --export-issues` adds history to the encrypted archive and writes separate
`<archive>.issues.jsonl` files from that snapshot. Review and apply the optional
[CronJob](install.md#back-up) only on a private volume. Rotate plaintext separately from `--keep`.
## Import order
Register upstreams and use the fresh installation's administrator profile. Recovery needs no
old administrator file, backup key or unseal file. Start with an empty installation and finish
before the first CI-enabled push or new issue. Import the named file, then its numbered parts
in order. Root milestones precede child milestones and ordinary issues. IDs descend per group.
```sh
oberth issue import copy.jsonl --dry-run
oberth issue import copy.jsonl
oberth issue import copy.jsonl.000002.jsonl --dry-run
oberth issue import copy.jsonl.000002.jsonl
```
A dry run checks data and conflicts without writing. Each file commits atomically and advances
numbering above its highest ID. Existing numbers refuse the file unless it is a complete replay.
Repeat the same file after a lost reply. "already imported" preserves later edits. Record order
and JSON whitespace do not matter. History order does.
## Copyable record
[issues-001.jsonl](examples/issues-001.jsonl) gives a count header and a closed issue with
ordered history. [IssueImportRecord](../internal/model/issue_import.go) defines the format.
Each UTF-8 JSON Lines file starts with the exact positive count. Each record requires a unique
`id` in 1–9223372036854775806, nonblank `title`, `state` (`open` or `closed`) and nonzero RFC3339
`created_at`. Closed issues need `closed_at`. Open issues omit it or use null. `short_title` takes
up to 60 characters on one line. `body`, `author` and `closer` preserve text and attribution.
After a reopening, `reopened_at` records when the issue reopened and `source_closed_at`
preserves the original closure even if the current `closed_at` changes or becomes null.
Register source names with `repo add --upstream <name>` or map all with `--upstream <local>`.
Keep the mapping on replay. Map empty or global sources unless marked `global: true`.
Omitted `kind` and `occurrences` default to `manual` and 1. `updated_at` defaults to the latest
supplied time. Offsets survive. History entries have `kind` (`comment`, `append`, `state`),
nonzero `at`, author, optional text and a state only for state entries.
Manual issues and milestones keep priority, sorted labels, milestone IDs and milestone due dates.
CI issues become manual copies with original text, repository and branch. Future failures create
separate CI issues. Operational leases, run links and credentials stay out of the copy.
## Conversions, loss and limits
Files and encoded requests each fit **1048576 bytes**. Lines and complete issues including
history and provenance each fit **131072 bytes**. Escaping can enlarge requests. Oberth never
truncates. A refusal identifies the line and known issue number. "No issues imported." confirms
no changes. Blank lines, null records, arrays, extra fields, invalid UTF-8, trailing JSON and
duplicate IDs fail. A final newline is optional. Field names ignore case. Last duplicates win.
For external migrations reserve 4096 bytes for metadata. If converting or shortening content,
retain the source and record losses in [losses.jsonl](examples/losses.jsonl). Never import it.
