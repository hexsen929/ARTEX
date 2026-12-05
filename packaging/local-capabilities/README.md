# Existing capability bundle on the BaaRai base

The bundle includes 53 additional skill directories and preserves the existing
`openai-intent-cleanup` adaptation. Together with the 11 unchanged BaaRai skills,
the source tree has 65 skill entrypoints. `zz-probe` is excluded.

This includes the previous exploitation, pivot, WebShell and fallback reference
skills. BaaRai's `edr-bypass-re` and `php2shell` definitions remain unchanged.
Imported frontmatter is normalized for the actual registry; legacy role and
tool-permission declarations do not silently grant access. Each imported entry
explains how to use current tool schemas and report unavailable legacy tools.

## Deployment and registration

Ship `skills/` beside the application using the normal release process. A file
in that directory is not automatically visible to any agent. Inspect the source
inventory without connecting to an application:

```sh
python3 scripts/import_capabilities.py
```

To inspect a **chosen test deployment**, supply its API origin and an access
token using `OPENAI_TOKEN`. The token is never written to the bundle or printed.
These commands are examples; they are not run during a build or on startup.

```sh
python3 scripts/import_capabilities.py --url http://127.0.0.1:8080
python3 scripts/import_capabilities.py --url http://127.0.0.1:8080 --bind-skills
```

Add `--apply` to create missing MCP definitions **disabled**. Add
`--bind-skills --apply` to explicitly enable the suggested imported-skill role
bindings in that chosen deployment. This last option intentionally enables the
listed imported skills; do not use it when you want to retain their disabled
state. It never changes BaaRai's built-in skill bindings, `auto`, or `mainagent`.
Repeated imports retain existing bindings and same-name MCP configuration.
The importer uses the native management APIs and does not alter engine,
approval, authentication, budget, browser or execution defaults.

MCP placeholder values are read from the invoking environment. The optional definitions cover `browser-cloak`, `js-reverse`, `jshook`, `ScopeSentry`, and the stdlib FOFA MCP. FOFA starts disabled; setting `FOFA_EMAIL` and `FOFA_KEY` supplies its encrypted per-MCP environment. Missing FOFA credentials remain empty and do not block disabled registration. `packaging/local-capabilities/fofa/fofa_mcp.py` uses HTTPS to the fixed FOFA API endpoint, refuses redirects and inherited environment proxies, limits results and response size, and never logs keys. Returned assets are leads, not proof of vulnerabilities or scope.
The `browser` definition is owned by BaaRai and is not imported. An existing
ScopeSentry definition also wins. Missing placeholders for other MCP definitions are reported as blockers;
their values and API response bodies are not printed. No connection, dependency
installation, task dispatch, tool refresh or tool execution is performed by the
importer. Enabling and testing a configured service uses the existing MCP page.
An incomplete plan/apply returns exit code 3 and lists blockers. A failed or
uncertain API write returns 2 and stops without retrying or claiming rollback;
re-read the target state before another import.

To register only FOFA, use the script shipped beside the chosen installation:

```sh
python3 scripts/import_capabilities.py --url http://127.0.0.1:8787 --only-fofa
python3 scripts/import_capabilities.py --url http://127.0.0.1:8787 --only-fofa --apply
```

This creates a missing FOFA definition disabled, without connecting to FOFA or
requiring credentials first. Configure its credentials and enable it later in
the existing MCP page. The profile suggests `planner`, `worker`, `pentest`,
`mainagent`, `verifier`, and `kb_curator`; only existing agents receive missing
FOFA visibility rows. Any existing visibility rule, including a disabled or
tool-specific rule, is preserved. An older server without the dedicated
missing-only binding endpoint is reported as unsupported; the importer never
falls back to the ordinary permission toggle. Other MCP definitions and skill
bindings are untouched by `--only-fofa`.

`jshook-guard.mjs` is included for that optional server's parent/stdin and memory
lifecycle. Node and the referenced MCP runtime are separate dependencies.

## Known dependencies and pending backend work

The POC module now supplies native `kb_search`, `kb_get` (including the `key`
alias), and `kb_add`, managed through BaaRai's tool bindings. Its independent
`/system/kb` page and `/api/kb/*` routes use versioned migration 0020. See
[poc-library.md](poc-library.md) for import and evidence-version semantics.
Legacy `redteam_*` operations still require their separate operator backend;
a skill reference does not register one.

`godzilla`, `memshell`, `supershell`, and `mdut` are referenced by old skills but
have no reusable service definition in this bundle. Their command, URL,
credentials and supported schemas must come from an actual configured service;
the migration does not fabricate or launch one. External scanner binaries,
Windows lab tools, Java, Python packages and native Mac resources are likewise
not installed by copying a skill.

The Shodan wrapper now requires `SHODAN_API_KEY`; its former built-in default
credential is not included. User-specific absolute installation paths have
been replaced in the migrated copies. Source and output hashes in
`skill-manifest.json` distinguish copied content from adapters. Tests validate
the real BaaRai skill registry and verify that the base skill bytes are retained.


## Offline knowledge bundle (explicit staging)

The new offline-resource staging helper accepts only the explicit release archive
and a required SHA-256. It extracts the SQLite reference databases and text
material without executing archive members, writes a read-only searchable FTS
index, rejects unsafe archive members, and never overwrites an existing staging
folder. Review the manifest before enabling the resulting resource root:

```sh
python3 scripts/import_offline_resources.py \
  /path/to/OpenAI-release.tar.gz /chosen/offline-resources \
  --sha256 <verified-archive-sha256>
```

Set `OPENAI_RESOURCE_DIR` on the OpenAI service to the staged directory, or place it
at `data/resources/offline`. The app exposes read-only corpus and CVE search. To
merge knowledge records, open `/system/kb`, inspect the dry-run and explicitly
confirm import; existing codes and local edits are preserved. Batch errors and
missing bodies are reported. Optional read-only share tokens expire within 24
hours and authorize only the read-only knowledge-export route; remote sync requires HTTPS to a
publicly-resolved address, rejects redirects, and previews before applying.
Exports larger than the 16 MiB JSON batch limit can be restored through the
streaming `/api/kb/restore` endpoint (512 MiB maximum). The page previews a large
file before applying it. Partial transfer errors include committed batch counts;
retries skip existing codes instead of replacing local edits.
No data package is silently imported or run at startup.
