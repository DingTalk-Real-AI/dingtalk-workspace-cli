# Context refresh management

All commands select one space with `--context-set`. Requests carry that space
in the MCP scope header; the service still enforces the current user's access.
The examples use placeholders. Obtain real space and source IDs from authorized
discovery/list results before running them.

Read metadata, including `generation`, the default `refreshPolicy`, and the
owner's category `refreshPolicies`:

```sh
dws ec stat --context-set <space-id> --view metadata --format json
```

Read all pending or historical change pages:

```sh
dws ec source log --context-set <space-id> --view pending --format json
dws ec source log --context-set <space-id> --view history --page-size 100 --format json
```

The default page size is 20; allowed values are 1–100. `--cursor` accepts an
opaque service cursor from the same space, view, and page size. DWS follows
all remaining pages, even after an empty page, and retains original source
cards, events, `canRefresh`, and `disabledReason` under `data.pages`. An
interrupted traversal returns `partial_failure` with confirmed pages and an
unknown remainder. A failed first page returns an error.

Immediately refresh one source using the real `sourceScopeId` from the list:

```sh
dws ec source refresh --context-set <space-id> --source-id <source-scope-id>
```

This write requires confirmation and retains server-side availability and
subscription checks. `accepted: true` produces `outcome: pending`, with a
suggested `ec source status` command; it does not prove learning or
publication completed. Source refresh has no operation key and is not
automatically retried. `--dry-run` previews any of these commands without
connecting to MCP or changing a setting.

For completion checks, read `ec source status` **before** submitting the
refresh and record that source's `learningGeneration`. Then wait for a newer
learning generation and completed publication:

```sh
dws ec source status --context-set <space-id> --source-id <source-scope-id> --format json
dws ec source refresh --context-set <space-id> --source-id <source-scope-id>
dws ec source status --context-set <space-id> --source-id <source-scope-id> --wait --wait-timeout 120 --after-learning-generation <previous-learning-generation> --format json
```

`--after-learning-generation` requires `--wait` and exactly one `--source-id`.
Use the source's learning generation, not the space's configuration `generation`.
An unchanged, missing, or older learning generation remains pending, even if its
old stages succeeded. A newer generation must also satisfy the existing source,
artifact, compile, publication, and space readiness checks. The algorithm's
published `SUCCEEDED` status is recognized alongside `READY`. The wait deadline
also bounds in-flight discovery and status requests; an expired local deadline
returns pending with `meta.operation.timed_out=true`, retaining the last complete
snapshot and the generation condition in `next_command`. Caller cancellation
remains an error.

For end-to-end acceptance, also find the added document's exact native ID in the
new generation's `ec item ls` and inspect its learning/publication result.
`SUBMITTED` history and completed items from the previous generation do not prove
that a new document has been learned. A generation increase by itself does not
attribute a run to a particular event or exclude another concurrent refresh.
