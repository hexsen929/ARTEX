# Existing capability bundle on the BaaRai base

The bundle includes 53 additional skill directories and preserves the existing
`artex-intent-cleanup` adaptation. Together with the 11 unchanged BaaRai skills,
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
token using `ARTEX_TOKEN`. The token is never written to the bundle or printed.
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

MCP placeholder values are read from the invoking environment. The optional
definitions cover `browser-cloak`, `js-reverse`, `jshook`, and `ScopeSentry`.
The `browser` definition is owned by BaaRai and is not imported. An existing
ScopeSentry definition also wins. Missing placeholders are reported as blockers;
their values and API response bodies are not printed. No connection, dependency
installation, task dispatch, tool refresh or tool execution is performed by the
importer. Enabling and testing a configured service uses the existing MCP page.
An incomplete plan/apply returns exit code 3 and lists blockers. A failed or
uncertain API write returns 2 and stops without retrying or claiming rollback;
re-read the target state before another import.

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
