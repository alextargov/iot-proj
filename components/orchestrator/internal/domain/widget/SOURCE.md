# Widget source storage

Migration 25 adds `widgets.code` and `widgets.workspace`: non-null text with an
empty-string default and an independent 1 MiB **byte** limit per field. Apply it
before deploying the updated orchestrator. Rolling it back destroys those
fields; export database-only source first. Older migrations are unchanged.

Create/update persist JavaScript and Blockly workspace together with widget
metadata in the existing transaction, before execution submission. All entity
converters and list/page/ID/scheduled reads include both fields. Updates scope
their SQL predicate to the caller's tenant, independently of entity fields.
Clones preserve source, workspace, device associations and schedule, remain
`INACTIVE`, and do not inherit the last-executed timestamp.

If either stored field is nonempty, database source is authoritative: single
widget queries, clones and manual/scheduled runs do not read a CR for source or
replace it with a stale CR. Rows with **both** fields empty retain the legacy
single-query/clone/run Application CR fallback. Read fallback does not backfill
the original row; legacy clone fallback is saved on the clone before commit.
Lists/export use stored values and do not perform per-widget cluster reads.
Empty source and workspace remain valid for draft saves; execution still
requires non-whitespace JavaScript. With empty-string defaults, an empty draft
and a legacy row cannot be distinguished for fallback purposes.

Seed SQL can insert JavaScript in `code` and Blockly XML in `workspace` (the
dashboard's existing `fromXml`/`toXml` format). No API, CR or running cluster is
needed to display or copy that source. SQL insertion does not trigger execution;
keep starter rows `INACTIVE` (sample cron expressions may remain configured).
A later manual run queues the
stored source and can create its first Application CR, while retaining tenant
checks, submission row locking and recovery of ambiguous writes.

Constructors and public service interfaces are unchanged. Tests run with
`go test -race ./internal/domain/widget ./internal/execution`; full database
regressions require the disposable instance created by
`bash scripts/test-backlog-database.sh` and never an application database.
