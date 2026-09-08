# regomigrate

Migrates Harness `policy-mgmt` Rego pipeline policies so they keep evaluating
correctly against a **v0** `input.pipeline` payload, a **v1** payload, or
both -- there is no version marker in the real OPA input, so the policy
itself has to be able to tell the shapes apart.

It does not touch Rego language syntax (Rego v0 vs v1 `opa fmt` style). It
only rewrites the *pipeline-shape accessor idioms* inside rule bodies
(`stage.type`, `step.identifier`, `.spec.execution.steps[_].step`, etc.).

## Targets

The tool only ever receives a `.rego` file, never a sample pipeline
YAML/JSON, so it can't infer on its own whether v0 pipelines still exist in
your org. Pick the target with `--target`:

- **`--target dual`** (default) -- v0 and v1 pipelines both still exist, or
  you're not sure. Keeps every v0-shape block and adds a v1-shape sibling
  right after it; the result understands both.
- **`--target v1`** -- fully on v1 going forward. Rewrites each block's
  v0-shape idiom in place, no v0 fallback; the result no longer understands
  v0 payloads at all.

## How it works

For each top-level rule/function block in a policy:

1. **References a v0-only accessor idiom** -- e.g. `stage.stage.type`,
   `step.step.type`. In `dual` mode a rewritten sibling is added right after
   the original (Rego unions rule definitions sharing the same head, so
   `is_deployment_stage(stage) { v0 form }` / `is_deployment_stage(stage) {
   v1 form }` just OR together). In `v1` mode the block is rewritten in
   place and the v0 form is dropped.
2. **No v0-shape dependency** (helper functions, constants, `contains()`)
   -- left untouched, already works under both shapes.
3. **Depends on a step type with no v1 mapping** (`BuildAndPushGCR`,
   `Chaos`) or one that can't be told apart from others once collapsed into
   v1's `run:` shape (`AquaTrivy`, `Bandit`) -- left v0-only and flagged in
   the report with the specific reason, rather than guessed at. In `v1`
   mode the report notes it's now dead code (can never match a v1 payload).

If any block needed migrating, one shared helper-function block is appended
once at the end of the file -- the functions the rewritten blocks call
(`_stage_type`, `_step_type`, `_stage_env_ids`, etc.), defined for both
shapes in `dual` mode or v1 only in `v1` mode. Re-running the tool on an
already-migrated file is safe: it detects the appended block and skips it.

The v0->v1 field mappings behind these helpers come from go-convert's own
`convert/v0tov1` step/stage converters, cross-checked against a real OPA
payload captured from the Harness platform. See the comment at the top of
`helpers.go` for known gaps (no reliable v1 marker for CI/Security/Custom
stages; ShellScript vs. Plugin/Container/Bitrise steps collapse into the
same v1 shape and are told apart on a best-effort basis).

## Output format

Always plain `.rego` text -- one file format in and out, no JSON/YAML. What
changes is which pipeline-shape idioms the rules inside it accept:

| | v0 payload | v1 payload |
|---|---|---|
| stage type | `stage.stage.type` (or `stage.type` once bound) | inferred from presence of `environment`/`service` |
| stage name | `stage.stage.name` | `stage.name` |
| stage steps | `stage.stage.spec.execution.steps[_].step` | `stage.steps` |
| step type | `step.type` | inferred (`HarnessApproval`, `K8sRollingDeploy`, `K8sRollingRollback`, `HTTP`, best-effort `ShellScript`) |
| step id | `step.identifier` | `step.id` |
| environment id(s) | `stage.spec.infrastructure.environment.identifier` / `stage.spec.environments.values[_].identifier` | `environment.id` / `environment.items[_].id` (can be multiple) |

In `dual` mode a migrated file has, per migrated block: the original
v0-shape block, a `# regomigrate: v1 sibling of the block above` comment,
and the v1-shape sibling. In `v1` mode the block is rewritten in place, no
comment, no sibling. Either way, one helper-function block is appended at
the very end. Unsupported blocks are left exactly as they were.

## Usage

Mirrors `convert/v0tov1`'s own CLI flag conventions.

### Single file

```sh
go run ./convert/regomigrate/cmd/regomigrate --file_path policy-mgmt/examples/pipeline-environment/pipeline.rego
```

Writes the result next to the original: `pipeline_dual.rego` by default, or
`pipeline_v1.rego` with `--target v1`. Prints a per-block report to stdout.

### Whole directory (batch)

```sh
go run ./convert/regomigrate/cmd/regomigrate \
  --input_dir policy-mgmt/examples \
  --output_dir /tmp/migrated \
  --pattern "pipeline*.rego" \
  --target dual
```

- `--input_dir` / `--output_dir` must be given together; walks `input_dir`
  recursively, mirrors the same relative structure into `output_dir`, and
  migrates every file whose name matches `--pattern`.
- `--pattern` defaults to `*.rego`. Files that don't match the pipeline
  shapes above (SBOM, GitOps, security-tests, feature-flag policies, etc.)
  are still processed and written out, but every block in them reports
  "unchanged" -- passed through byte-for-byte.
- `--target` defaults to `dual`; there's no per-file override, so pick
  whichever matches whether v0 pipelines still exist anywhere under
  `--input_dir`.
- Exactly one of single-file mode or directory mode must be used.

### Reading the report

```
pipeline-environment/pipeline.rego: 2 block(s) migrated, 2 unchanged, 0 unsupported
```

- **migrated** -- rewritten (gained a v1 sibling in `dual`, or rewritten in
  place in `v1`).
- **unchanged** -- no v0-shape dependency found; already works as-is.
- **unsupported** -- left v0-only, with the reason printed underneath (e.g.
  `references step type "Chaos", which has no v1 mapping in go-convert`).
