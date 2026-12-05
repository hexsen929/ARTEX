# Task and global reference documents

`/function/references` and `/api/references/*` manage uploaded reference text
independently of the embedded ATT&CK/WSTG/CWE taxonomy and POC library. Text,
Markdown, CSV, JSON, YAML and DOCX reuse the established inert parser. PDF uses
an optional, bounded Poppler process under the native executor identity and
environment. The Docker image includes Poppler; native installations can use an
already-installed `pdftotext`. The settings endpoint reports availability.
Original uploads are not retained.

Migration 0021 adds only feature-owned reference tables. Each document has an
immutable task owner (0 = global), a version, and overlapping Unicode chunks.
Edits and deletes require the current version. Size, document-count and chunk
quotas apply to ordinary writes and archive restoration. Metadata lists omit
full bodies. HTTP management remains under BaaRai's normal authentication.

`reference_search` and `reference_get` are native, bindable host tools. Their
scope is derived from the actual run context; tool arguments cannot select a
foreign task. An inactive or archiving task cannot use even the global library.
The administration list can show all documents without granting that visibility
to any agent. Retrieved chunks remain reference data and do not prove goals or
change task instructions.

Keyword retrieval is always available without an embedding service. Optional
semantic retrieval uses the explicitly configured OpenAI-compatible embedding
endpoint, validated by BaaRai's native model URL and socket guards, including
`OPENAI_LLM_PRIVATE_ENDPOINTS`. Redirects and implicit proxies are not used.
API keys use the existing `secret.key` encryption and rotation registry. A
changed endpoint requires a replacement key or explicit clearing; configuration
responses expose only `has_key`.

An operator installs pgvector explicitly if semantic retrieval is needed. The
index action can provision only the fixed reference_vectors table once the
extension exists. Neither startup nor document upload sends embedding requests.
Indexing sends selected chunks to the configured endpoint. Semantic search sends
the query only when an eligible current index exists. Unavailable or stale
semantic retrieval falls back to keyword search with a visible reason.

Vector publication checks the document owner/version, chunk count, configured
dimension and configuration epoch. Editing a document removes its old chunks
and vectors; changing the model/settings invalidates previous indexes.

Archive format 4 includes task-owned reference documents. Older archive formats
1–3 remain readable. Compaction moves those documents into the native archive;
restoration validates task ownership and quotas, rebuilds chunks, and requires
explicit reindexing instead of trusting archived embeddings. The native task-row
lock and archive states fence writes during queueing, compaction and restoration.
Global documents and embedding credentials are not included in task archives.
