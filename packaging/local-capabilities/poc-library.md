# POC reference library

The independent `/system/kb` page supports metadata/content editing, category,
polarity and verified/unverified filters, keyword/content search, reuse counts,
JSON import, configured legacy SQLite import, and capture of a task's currently
verified findings. These references coexist with BaaRai's embedded taxonomy and
RSI lessons; neither existing subsystem is replaced.

Migration `0020_poc_library.sql` adds the library and its two optional settings.
`kb_search`, `kb_get` (also accepts `key`), and `kb_add` use the existing native
host-tool catalogue, per-role binding, overrides, guard and execution path.
Read tools default to Worker/Planner/Pentest/MainAgent; add defaults to
Worker/Pentest. Existing same-name definitions and explicit disabled settings
remain authoritative. Agent adds preserve an existing same-code entry; a human
can edit it in the management page.

Preflight and automatic capture default off. Preflight can supply at most seven
metadata references to a Planner/Worker run which retains both native read
tools after permission and Tool RAG filtering. It uses the existing per-message
data envelope; no full script is implicitly inserted into a system prompt.

Automatic capture considers findings created after it is enabled. A manual
`POST /api/tasks/{id}/kb-capture` can capture historical current findings, in
batches of up to 100. Each finding/evidence-version pair has a stable code.
Changed evidence, a withdrawn verdict, or a removed source prevents stale
linked material from being retrieved as a current reference. Conditional
negative evidence remains conditional; library labels do not modify or prove
any task's findings or goals.

JSON import accepts an `entries` array under the API's 512 KiB request limit;
the page caps source files at 500 KB. It is atomic and does not overwrite
existing codes. A transferred finding ID is retained as `origin_finding_id`,
not attached to an unrelated finding with the same numeric ID in the new DB.

For the existing standalone `knowledge.db`, configure `OPENAI_KB_DIR` in the
chosen deployment, then explicitly invoke `/api/kb/import` or use the page.
Import uses SQLite read-only mode, imports metadata and stored content, retains
usage counters, and never follows or executes a POC path. Repeated imports
preserve edits. No import runs on application startup. Runtime data, private
configuration, credentials and actual library records are not included in source.

The module stores reference content and makes it available to already-bound
native tools. External scanners, C2/WebShell services, Java/Python toolchains,
and the legacy `redteam_*` backend are separate migration items.
