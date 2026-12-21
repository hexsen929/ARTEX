# ARTEX V0.5 feature comparison and port status

The V0.5 Linux package contains a stripped ARM64 executable and a separate source offer. The corresponding Go and TypeScript source archive was not available. This port reconstructs behavior from the update notes, shipped database schema, and bounded static REA observations. Those sources establish some data contracts but cannot prove hidden runtime behavior or exact parity with the closed executable.

## Evidence

| Artifact | SHA-256 | What it establishes |
| --- | --- | --- |
| Linux ARM64 release archive | `e6a97e5ca0ec30e8b8fa8eb3c516ca0f286b812c7da5d46d21c292ad8e74bcba` | Identity of the supplied package |
| Linux ARM64 `artex` executable | `d97b82f50fe173385d490d8a13f6e824c6a095e4d4ab7e79e4efe14f72180327` | Identity of the executable inspected by REA |
| `ARTEX-V0.5-更新说明.md` | `81c907b26804f20fd3e5b3cccb46d5002c928bc46219560a9a8831099ed5750f` | Product-level feature requirements |

REA identified Linux ARM64 and Go 1.26.12 build metadata and inferred 19,295 static Go strings. It did not recover source mappings or runtime behavior. The matching source bundle remains unavailable.

## Feature comparison

| V0.5 area | Mac port | Remaining boundary or reconstruction choice |
| --- | --- | --- |
| Independent pentest agent | Retains the `pentest` full-flow agent and adds the task-bound `recheck_arbiter` for route-exhaustion review. | Arbiter prompt and retry interval are reconstructed. Confirmation requires three variants, changed identity and method, saved evidence for every attempt, and fewer than two abnormal responses. |
| Remove supervisor and experimental worker variants | Does not add the V0.5 package's Web or reverse worker variants or a new conductor. Its worker-role skills are excluded from active skill discovery. | Existing Mac specialist templates and task conversations remain because earlier direction was to preserve useful existing behavior. |
| Strategy ladder | Three consecutive completed intents with server-corroborated observed negative facts cap further depth priority at 2. If no breadth or change-axis intent is open or running, another read-only breadth intent is queued. Inconclusive, interrupted, and unverified work does not count as negative. | The count of three and priority cap are reconstruction choices. |
| Parameter baselines | `record_fact` enforces a real-value positive baseline and a distinct nonexistent-value control for recognized parameter-test descriptions. It checks comparable user-agent, response status, delay, parameter hit, snippet, and difference. | Trigger detection uses text markers and can miss differently phrased parameter tests. |
| Route matrices and independent review | Route-exhaustion claims require one unique matrix row per declared step with observed responses, variants, identities, and methods. Counts are checked server-side. An executor matrix creates a review candidate, and only an independently bound arbiter can authorize closure. | Under 80% coverage, fewer than three variants, unchanged identity or method, and two or more 429/5xx/timeouts leave the route unverified. Reviewer prompts and semantic interpretation are reconstructed. |
| Shortest report chain | Adds shortest-path steps and explanation when the reported chain is more than twice as long. | A shortest path is not yet mandatory for every high-impact finding at registration time. |
| Hint closure | `record_fact` closes a named hint only when its evidence is tied to recorded activity or a recorded operator message. | This extends the existing provenance model. |
| False-positive reopening | A new exact finding fingerprint can reopen an earlier false positive when task and affected assets match. Fresh corroborated evidence is required, old verification history remains intact, and an independent verification check is queued. Both `record_fact` and `report_finding` support explicit finding IDs. | Automatic matching requires structured affected assets. A reopened finding remains unverified until the independent checker finishes. |
| Asset counts | Reports show task-attributed stored assets alongside distinct assets anchored by task facts and findings. | Discoveries never linked into the graph cannot contribute to the second count. |
| Task request level and risk | `ext_noise_level` 0 follows global pacing, while 1, 2, and 3 select quiet, balanced, and aggressive for platform-owned WebFetch and HTTP custom tools. Controls appear on task lists, dashboard cards, and details. Per-host 403/429 responses raise response/discovery risk. Sampled ordinary responses lower it slowly. Business impact is editable, and planner/worker prompts receive task-local risk context. | The numeric request mapping is reconstructed. Raw scanners and commands that bypass platform HTTP clients are not governed. Risk context remains advisory and does not replace target pins or approvals. |
| Proxy protocol probes | Keeps the Mac per-node asynchronous checks, incremental results, credential management, individual checks, multi-select delete, and routed-IP probe. | Egress tests depend on the configured IP-echo service being reachable. |
| Related-domain discovery | Verified SAN, shared-backend, favicon, cookie, ICP, and external-link evidence accumulates task-local suggestions. At least two verified facts and two signal classes reach the selected automatic scope-admission threshold. Lower-confidence suggestions remain reviewable. Target approval pins stay separate. | The threshold is reconstructed. Host extraction relies on text evidence and does not infer every DNS or certificate relationship. |
| Dashboard and notifications | The dashboard is the default landing page. New browser installs use dark Neon with the existing green accent. The operations panel filters paused and terminal tasks and refreshes every 30 seconds. Successful login and individual goal notifications are retained, and proven-goal messages include completed/total progress. | Existing saved browser preferences take precedence. Notification delivery remains channel configured and opt-in. |
| Evaluation sample library | Adds hash-only samples, normalized clues, reviews, quarantine, t0/t1/t2 trust tiers, reusable rules, APIs, and an evaluation page. Quarantined samples do not contribute to rule recomputation. | Rule activation currently uses five reviewed samples, three verified source kinds, and 90% precision. These thresholds are reconstruction choices. Sample bytes are never uploaded. |
| Knowledge and tool data | Adds a hash-checked offline staging importer and read-only search for the knowledge, CVE, Trickest, Exploitarium, wordlist, payload-template, and text-reference portions of the V0.5 package. | Linux and Windows executables are not exposed as macOS commands. Native macOS equivalents require separately verified assets. |
| Knowledge self-cleaning | Remains unimplemented, as stated in the release notes. | No expiry or automatic conflict-retirement policy was inferred. |

## Resource staging

The importer verifies the supplied archive hash, refuses to overwrite an existing destination, reads source databases without mutation, and never executes imported files. The validated local staging directory is `/private/tmp/openai-v05-validation/offline-resources`. Its manifest records 55,203 selected files and 1,159,103,223 uncompressed input bytes, 30,198 unique searchable documents, 9,727 knowledge entries, 213,274 CVE rows, and 227,802 Trickest rows. It skipped 17,534 duplicate text files and truncated 27 documents only in the search index. Source files remain intact.

The extracted staging directory and the 16,752-file `_domains` skill corpus are local-only. The corpus resides under the repository's ignored `/data/` path. Neither the extracted resources nor the skills corpus is tracked in this GitHub branch or embedded in its release package. The public GitHub repository would receive roughly 700 MB of compressed resource data, so publication is pending explicit approval. The released code remains functional with its existing local knowledge resources, and imported references never establish current-target evidence.

Database changes use append-only migrations 0043–0050. Task archive format 8 restores empty V0.5 extension tables when reading supported format 1–7 archives.
