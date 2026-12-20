# V0.5 feature comparison and port status

The Linux release does not contain Go or TypeScript source. Its `SOURCE-OFFER.txt` says the corresponding source archive is distributed separately. This comparison therefore uses the V0.5 update notes, the shipped SQL schema, and static REA observations from the ARM64 executable.

## Evidence

| Artifact | SHA-256 | What it establishes |
| --- | --- | --- |
| `ARTEX-LLM-V0.5-Linux-arm64.tar.gz` | `e6a97e5ca0ec30e8b8fa8eb3c516ca0f286b812c7da5d46d21c292ad8e74bcba` | Exact supplied release archive |
| Linux ARM64 `artex` binary | `d97b82f50fe173385d490d8a13f6e824c6a095e4d4ab7e79e4efe14f72180327` | Exact executable inspected by REA |
| `ARTEX-V0.5-更新说明.md` | `81c907b26804f20fd3e5b3cccb46d5002c928bc46219560a9a8831099ed5750f` | Product-level feature requirements |

REA evidence `ev_516ec699f63dcc4d2c56951614e20f73accfa5580fab734bb07e92951e02e4e0` identifies the binary as Linux ARM64, built with Go 1.26.12, with 50 module dependencies. The scan inferred 19,295 static Go strings. It does not recover source mappings or runtime behavior, and string candidates longer than 4,096 bytes were truncated. Ghidra was not configured, so no native decompilation was available.

The shipped SQL independently confirms `eval_samples`, `eval_clues`, `eval_rules`, `target_risk`, `tasks.ext_noise_level`, finding status metadata, the `reopen_candidate` check kind, and `exploration_nodes.resolved_at`. Those declarations establish data shape, not the server logic that uses them.

## Comparison

| V0.5 area | Mac source before this branch | Port status and difference |
| --- | --- | --- |
| Task request level | Global `off/quiet/balanced/aggressive` profile only | Added per-task 0–3 selection. 0 follows global, 1 maps to quiet, 2 to balanced, and 3 to aggressive. This mapping is a reconstruction choice because the binary and release notes do not specify the exact rates. WebFetch and HTTP custom tools use it. Raw scanners and commands bypassing the proxy remain outside this governor. |
| Default console | Login redirected to the task list. The dashboard existed. | Login now opens the dashboard. Its current-task panel filters paused and terminal tasks. New installations default to dark `Neon`, which uses the existing green accent theme. Saved browser preferences still take precedence. |
| Notifications | Finding, task completion, and proven-goal events supported Telegram and other configured channels. | Added an opt-in successful-login event. It contains the sign-in source IP and no password. Each channel must enable `Successful login` before delivery. |
| Parameter evidence | Fact provenance was checked, but no required positive/control pair existed. | Added structured positive baseline and negative control validation for intents or facts explicitly mentioning parameter tests. It checks a real baseline value, distinct control value, HTTP statuses, same user agent, interval, baseline hits, snippet, and observed difference. The text classifier can miss differently worded parameter probes. |
| Hint closure | Hints could remain active after a corresponding fact was confirmed. | Added `resolved_hint_id` to `record_fact`. A hint changes to resolved only when the fact quotes activity the server can verify (or a recorded operator message). The write and hint transition share one transaction. Unverified claims leave the hint open. |
| Shortest report chain | Structured observed reproduction steps existed, with no separate shortest chain. | Added an optional shortest path capped at five steps and an explanation requirement when the observed chain is more than twice as long. Existing findings remain readable. A high-impact finding without a shortest path is not yet rejected at registration time. |
| Proxy protocol probes | The Mac source already had per-node asynchronous proxy checks, protocol discovery, and responsive controls. | Retained the existing implementation. No V0.5 proxy pool replacement was needed. |
| Scope discovery | Recon network suggestions required operator approval and were not execution pins. | Preserved that approval boundary. V0.5's automatic related-domain discovery and automatic scope admission are not ported. New suggestions must not silently become authorized targets. |
| Independent route arbiter | Planner hypotheses and finding verification existed, but no dedicated reviewer enforcing identity change, method change, and three variants. | Not ported yet. The update notes describe the contract, but REA did not recover enough implementation logic to establish exact reviewer prompts, state transitions, or retry behavior. |
| Negative route matrix | Facts could record negative results without a structured route matrix. | Not ported yet. The notes and schema expose the concept, but no complete server contract was recoverable from the shipped binary. |
| Target risk image | No per-task, per-host response/discovery risk record was found in the Mac schema. | Added a task/host risk table, automatic feedback from platform WebFetch and HTTP custom tools, and a task overview panel. 403/429 raise the response and discovery estimates. Ten ordinary 2xx/3xx responses lower them slowly. 5xx responses do not count as route evidence or lower the risk. Business impact remains the documented default of 3. Manual business-impact editing and planner/approval policy injection are still pending. |
| False-positive reopening | Findings had verification and retest history, but new evidence did not automatically reopen a false-positive finding. | Not ported yet. The required evidence threshold and conflict handling need a complete transition design to avoid reopening on unrelated evidence. |
| Dual asset counts | Asset APIs report normalized database records. | Not ported yet. The source has no separate count for discovered-but-not-ingested observations. |
| Evaluation sample library | No sample, clue, or rule tables existed. | Not ported yet. V0.5 stores hashes and normalized clues, not sample bodies. Trust promotion and quarantine behavior require server/API/UI logic beyond the SQL shape. |
| Skills and bundled data | Mac source already had its own skills, capabilities, and knowledge stores. | The Linux archive contains separate large `skills/`, `redteam/`, and `data/tools/` payloads. They are not copied into the Git source branch. The release package is not a source checkout, and no Mac-compatible asset manifest or redistribution workflow was supplied. |
| Specialized agents | Mac source already had specialist templates and task-bound expert conversations. | Retained the current Mac behavior. V0.5 removes some experimental worker variants, while the earlier instruction was to preserve the stronger parts of both editions. |

The worktree keeps its append-only migration history. Migrations 0043 through 0045 add task request levels, evidence-backed hint resolution, and the per-task target risk profile without replacing the existing schema.
