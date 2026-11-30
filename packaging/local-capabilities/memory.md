# Optional managed long-term memory

The independent `/function/memories` page and `/api/memories/*` routes manage
reference experience beside BaaRai's existing RSI lessons. Recall, automatic
learning and global sharing all start disabled in migration 0022. Existing
RSI extraction, off/shadow/inject modes, tool permissions, task engine, model
routing and retry settings retain their original behavior.

Manual notes support task/conversation provenance, environment/method/diagnostic
or task-only target records, applicability, tags, allowed recall roles, expiry,
versioned editing, disable and deletion. Edits never sever automatic provenance.
Deletion retains source suppression metadata so an old completed stage cannot
silently recreate a removed note. Source changes and task archival/deletion
invalidate dependent entries. Target notes are restricted to their original task.
Cross-task general experience requires the explicit global-sharing setting.

Automatic learning operates on completed native intent/task stages, settled for
at least 30 seconds. Only bounded complete fact summaries with native IDs and
applicability conditions enter the extraction input. It does not ingest raw
HTTP, tool bodies, task instructions, full transcripts or generated digests.
One extraction call receives no tools and can propose at most three short notes.
Candidate evidence IDs and all supplied technical conditions are rechecked;
notes remain historical, unverified experience rather than new findings.

The persistent queue keeps source version/fingerprint, configuration epoch,
lease token, bounded retries, recovery and safe result categories. Starts and
actual HTTP attempts have separate hourly ledgers. Every SDK retry checks the
current source/settings/lease immediately before transport. A revoked source or
old lease cannot publish a late result or regain ownership after takeover.
Explicit history review advances through at most 50 stage identities per page;
an empty page can still have a continuation cursor. Queueing is not completion.

Primary Planner/Worker/MainAgent/chat calls retrieve fresh notes per completion,
without modifying the harness's saved system prompt. Current task/conversation,
role, source, revision and expiry are checked again after model queueing at each
real HTTP attempt. A request already admitted and in flight cannot be recalled.
The formatted UTF-8 byte budget gives the existing RSI block priority and omits
exact duplicate lesson content; it is a conservative byte cap, not a tokenizer.

Temporary memory/extraction calls suppress normalized body and raw-wire recording
while keeping usage/context-size metering. Side-question checkpoint copies in private recall scopes strip
only the dedicated transient memory segment; ordinary request cloning stays unchanged. Ordinary request/recording behavior
is unchanged when no memory is involved. Configured model keys and common secret
patterns are checked without logging compared values. These checks are bounded
screening, not proof that arbitrary prose contains no secret.

The task archive format remains 4. Global memory tables are deliberately outside
individual task archives. Native completion-generation metadata is defaulted for
old archive rows and retained during restoration; reference-library documents
continue to use the existing format-4 path. No historical memory is imported from
the installed application automatically.

The new feature does not grant additional target access or execution tools. It
uses the existing selected concrete model/profile for extraction and preserves
BaaRai's model failure behavior outside memory-specific contexts. No instruction
file or config.toml integration is added.
