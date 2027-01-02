# OpenRiti linter CLI guide

Use `riti lint` to check OpenRiti YAML before applying it or submitting a pull request. It checks resource schemas, references, and supported CEL expressions, can repair common typos, and can run pre-render and post-render validation.
The linter is part of the `riti` executable. No separate linter or language-server process is needed.
Jump to: [commands](#command-reference), [file/folder scope](#choose-what-to-validate), [flags](#validation-options), [rendering checks](#pre-render-and-post-render-validation), [rendered manifests](#render-kubernetes-manifests-locally), [repairs](#repair-common-mistakes), [output](#read-validation-results), [CI](#exit-codes-and-ci), [suppressions](#suppress-a-document-diagnostic), or [troubleshooting](#troubleshooting).

## Quick start

From a terminal where `riti` is installed, configure the intended OpenRiti control plane before logging in. A fresh installation defaults to `http://localhost:8080`. If your control plane is elsewhere, set `OPENRITI_API_ENDPOINT` to its URL before the first login creates the initial context.

For an existing configuration, select a context with `riti config context use <context-name>` or update its control-plane URL with `riti config controlplane update <controlplane-name> --url <control-plane-url>`. The environment variable supplies the initial default; it does not replace a stored context's URL.

Then log in and validate the current directory:

```sh
riti login
riti lint
```

This scans the current directory and its subdirectories. Pass a folder to scan it instead, or pass a file to validate it directly:

```sh
riti lint ./directory/component.yaml
```

Use `./riti` if the executable is in your current directory, or its absolute path for a custom build. On Windows, the executable is `riti.exe`. Quote paths containing spaces, for example `riti lint "./my directory/component.yaml"`.

### Authentication

Validation requires the existing CLI authentication. Run `riti login` first when security is enabled. The CLI refreshes expired credentials when possible; if it cannot authenticate, it stops validation and asks you to log in. It does not open the login flow automatically.

Use `riti login --help` for login options; configure the control-plane endpoint through the environment or context settings described above. Existing security-disabled control planes follow the normal CLI policy. Help does not require a validation login.

## Command reference

| Command | Purpose |
| --- | --- |
| `riti lint` | Recursively validate the current directory. |
| `riti lint <folder>` | Recursively validate the specified directory. |
| `riti lint <file>` | Validate one file. |
| `riti lint --batch <folder>` | Validate YAML directly inside a folder. |
| `riti lint --recursive <folder>` | Validate YAML in a folder and all subfolders. |
| `riti lint template [file\|folder]` | Render local Components as Kubernetes YAML. |
| `riti lint --help` or `riti lint help` | Show validation options. |
| `riti linter --version` | Show the binary version and its embedded YAML and CEL assets as JSON. |

`riti lint --help`, `riti lint -h`, and `riti lint --h` also show the overview. Use `riti version` for the installed CLI version.
There is no `riti lint config`, `riti lint render`, or `riti lint completion` command.

### Inspect embedded assets

```sh
riti linter --version
```

This informational command lists the YAML templates/schemas and CEL environments embedded for the current binary's release. It requires no configuration, login, or cluster connection and does not read or change local configuration. Run `riti linter` without the flag to show help; use `riti lint` to validate files.

The JSON `version` field is the actual binary version. The `latest` field identifies the selected embedded asset version, `versions` contains only that version, and `files` maps its YAML and CEL file paths plus `template-version.json` to their embedded SHA-256 digests. For example, binary version `1.4.0-m.4` selects assets for `v1.4.0`. Historical asset versions are excluded from this report. A release binary with missing matching YAML or CEL assets returns an error.

Development builds reporting `not-set` select the latest version in the embedded manifest while retaining `not-set` in the JSON `version` field. Local template-version settings and files do not affect this inventory.

## Choose what to validate

### One file

```sh
riti lint ./directory/component.yaml
```

Multi-document YAML files using `---` are supported. Normal validation reads files from disk; save editor changes before running the CLI.

### A folder without subfolders

```sh
riti lint --batch ./directory
# Short form:
riti lint -b ./directory
```

### A folder and all subfolders

```sh
riti lint --recursive ./directory
```

Directory validation is recursive by default. Run `riti lint` or `riti lint .` to scan the current directory. Use `--batch` to stay at the top level. Pass one target per invocation.

Folder discovery selects `.yaml` and `.yml` files with a recognized OpenRiti `apiVersion` declaration, such as `openriti.dev/v1alpha1`. Legacy `openchoreo.dev/v1alpha1` declarations are also supported. Other files are skipped. An empty scan succeeds, so check your target path if you expected findings. An explicitly named file without a recognized API declaration fails validation.

Discovery is line-based: `apiVersion:` must start a YAML line after optional indentation. Valid flow-style documents such as `{apiVersion: openriti.dev/v1alpha1, kind: Project}` may be skipped, allowing a folder scan to succeed without validating them. Use a block-style line such as `apiVersion: openriti.dev/v1alpha1` so discovery recognizes the file.

### Reference and dependency scope

| Mode | Resource-name lookup | Referenced parameter/environment-config schemas and runtime validation inputs |
| --- | --- | --- |
| One file | Recursively searches the containing Git repository when Git root detection succeeds; otherwise, searches only the file's containing directory and its subdirectories. | Uses OpenRiti YAML directly in the file's directory. |
| `--batch` | YAML directly in the selected directory. | Uses that same directory's selected files. |
| `--recursive` | YAML throughout the selected directory tree. | Uses that same tree's selected files. |

A `location-not-found` warning means the name was not found in the local lookup scope. CLI linting does not receive the VS Code extension's cluster-resource feeds, so this warning alone does not prove a resource is missing from the cluster.

For resources spread across directories, prefer `--recursive` on a common parent that contains the Component, Workload, ComponentType, Traits, and other dependencies. The CLI validates the selected tree; it does not automatically limit a broad scan to the project currently open in VS Code.

## Validation options

Place options before or after the file or directory path.

| Option | Meaning |
| --- | --- |
| `-b`, `--batch` | Scan the folder's top level only. |
| `-r`, `--recursive`, `-recursive` | Scan the folder recursively. |
| `-o <format>`, `--output <format>` | Write `json`, `yaml`, or `text` to stdout. |
| `--otext` | Explicitly select the default human-readable output. |
| `--fix` | Repair supported typos and formatting in place, then validate again. |
| `--render` | Enable post-render checks for a file. Folder scans run them by default. |
| `--run-render-validation=skip`, `-rv=skip` | Skip post-render checks. Pre-render checks still run. |
| `-p N`, `--parallel N` | Set folder-validation workers; default follows Go's available processor parallelism. |
| `-q`, `--quiet` | Print only errors in the selected output format. Successful scans, including warning-only scans, produce no output. |
| `-v`, `--verbose` | Include full paths, columns, and diagnostic codes in text output. Write debug details to stderr. |
| `--no-color` | Accepted for compatibility. Text output uses plain severity labels by default. |
| `-h`, `--help` | Show help. |

The single-dash long forms `-fix`, `-no-color`, and `-template-version` are also supported. Use `--render` with two dashes.

Examples:

```sh
riti lint --recursive --parallel 4 ./directory
riti lint -q
riti lint --quiet --no-color ./directory
riti lint --recursive --verbose ./directory
```

## Pre-render and post-render validation

Document checks include required fields, types, unknown fields, supported references, literal value checks, and CEL expression syntax/type checks in supported template resources.

Pre-render checks validate concrete resource inputs and cross-resource rules using the definitions available in the selected files. They run by default in folder and single-file validation in every output format.

Folder scans also render the discovered resources and evaluate their post-render rules by default. This applies to both recursive and batch scans, including bare `riti lint` in the current directory.

If the renderer encounters a rule failure already reported during pre-render validation, the report shows it once under pre-render validation. The post-render section still reports failures found only during rendering or in the generated resources.

```sh
riti lint ./directory
riti lint -b ./directory
```

To run document and pre-render checks without rendering, use `riti lint ./directory --run-render-validation=skip` or `riti lint ./directory -rv=skip`. For a single file, add `--render` to run post-render checks.

For example, a platform rule can reject a replica count above its allowed maximum before rendering, or a privileged container after rendering. The actual policies depend on the resource definitions; these examples are not universal defaults. Rendering validation checks the generated resources; it does not apply them.

Include the necessary Component, Workload, type, and Trait definitions in the scan. Missing dependencies can cause rendering errors, such as `no Workload for Component ... was found in the active directory`.

For a single-file invocation with `--render`, the linter uses OpenRiti YAML siblings in the same directory to assemble the rendering bundle. For files distributed across subfolders, use `--recursive` on their common parent instead.

To save render findings as a structured report:

```sh
riti lint ./directory -ojson > lint-report.json
```

## Render Kubernetes manifests locally

`riti lint template` validates local inputs and runs the Component renderer after authentication. Run `riti login` first when security is enabled. Validation and rendering use local files and require no Kubernetes cluster connection. It writes the generated Kubernetes manifests as a multi-document YAML stream. Each manifest starts with a `# Source:` comment naming the Component YAML file relative to the scanned directory. For single-file input, the comment shows the filename. `riti lint . -oyaml` writes a validation report for the current directory in YAML.

```sh
riti lint template
riti lint template ./directory > rendered.yaml
riti lint template ./component.yaml
riti lint template ./directory --environment development
riti lint template ./directory --project doclet --namespace default --environment development
```

With no target, the command recursively scans the current directory. A directory renders all selected Components in its tree. A file renders the Components declared in that file and checks relevant YAML in the same directory for dependencies. Before filtering by environment, the command applies the same YAML, schema, and pre-render checks used by `riti lint` to the input scope. Include the Workloads, types, Traits, and any environment resources needed for rendering. The renderer resolves namespaced resources within each Component's namespace and can use cluster-scoped definitions from the scan. It uses local metadata defaults when cluster values are unavailable.

When a Component has one ReleaseBinding, the command uses it. When it has several, pass `--environment` to select a binding. With that flag, the command renders only Components bound to the named environment. No matches or multiple matches for one Component cause an error. Use `--project` and `--namespace` together to render only that project’s Components. The scan still validates its full input directory and makes shared dependencies available.

Validation diagnostics go to stderr. Warnings allow rendering to continue. Successful rendering returns `0` and prints any post-render policy findings to stderr. Input, validation, dependency, render, and duplicate-manifest failures return `1` with empty stdout. Invalid command usage returns `2`.

## Repair common mistakes

Apply repairs to a file or directory:

```sh
riti lint --fix ./directory/component.yaml
riti lint --recursive --fix ./directory
```

`--fix` can correct unambiguous misspelled field names, resource kinds, and schema-defined enum values. It also removes trailing whitespace, normalizes CRLF line endings to LF, collapses repeated blank lines, and normalizes the final newline while protecting block-scalar content.

For example, `componentTyp` can be corrected to `componentType` when that is the only suitable schema field. Repairs do not invent missing values, convert every incorrect data type, or fix rendering policies. Ambiguous candidates and edits that would overwrite an existing field are left unchanged. Files that cannot be parsed are reported rather than rewritten.

Writes are atomic and preserve the file's permission mode. Review the resulting diff before committing. The report normally describes remaining findings after repairs, and text summaries count files actually rewritten.

## Read validation results

Text, JSON, and YAML show the same validation findings. Choose one output option per invocation. The option can go before or after the target path.

| Format | Equivalent options |
| --- | --- |
| Text (default) | `--otext`, `-otext`, `-o text`, `--output text` |
| JSON | `-ojson`, `-o json`, `--output json` |
| YAML | `-oyaml`, `-o yaml`, `--output yaml` |

### Text output

Use `--otext` to select human-readable output explicitly:

```sh
riti lint ./directory/component.yaml --otext
riti lint ./directory --otext
```

Text output groups findings by validation phase. It shows the file name and 1-based line number when available. YAML findings show the message on the same line as the location. A misspelled field can include a hint below the message when there is a single close schema match and that field is absent from the mapping. Pre-render and post-render findings put both messages and hints below the location.

```text
YAML VALIDATION
  WARN  project.yaml:12  Consecutive blank lines
  ERROR project.yaml:15  Unknown field "specc"
        Hint: Did you mean "spec"?

PRE-RENDER VALIDATION
  ERROR component.yaml:35
        Service port must be 1024 or higher.
        Rule defined at: platform/component-types/service.yaml:24

POST-RENDER VALIDATION
  ERROR workload.yaml:11
        Container "main" uses an invalid image reference.
        Rule: built-in (image-latest)
        Affected Component: projects/doclet/components/collab-svc/component.yaml:1
        Hint: Specify a version tag or image digest.
```

Only phases with findings are displayed. Use `--verbose` to see full paths, column numbers, diagnostic codes, and detailed messages. Text summaries report errors, warnings, and rewritten files when applicable. Folder timing details are written to stderr.

Render findings show the rule definition and affected input when those locations are available. For a rule evaluated on generated Kubernetes resources, the affected Component identifies the render that produced them. Built-in rules are identified by code because they have no YAML definition.

### JSON and YAML output

```sh
riti lint ./directory/component.yaml -ojson
riti lint ./directory --output json
riti lint -o yaml ./directory/component.yaml
riti lint ./directory -oyaml
```

Use `-ojson` in place of the retired `-obj` and `--obj` flags.

The report contains `linter_version`, `schema_version`, and `runs`. Each run currently retains the legacy tool name `occ linter` and has a `results` array. Each result can contain:

| Field | Meaning |
| --- | --- |
| `ruleId` | Diagnostic code, for example `unknown-field`. |
| `relatedLocations` | Rule definition and affected Component locations, when available. |
| `level` | `error`, `warning`, or `note` for informational/hint findings. |
| `message.text` | Description of the problem. |
| `locations[].physicalLocation.artifactLocation.uri` | Source-file location. |
| `locations[].physicalLocation.region` | 1-based `startLine` and `startColumn`, when available. |
| `suggestion` | Suggested repair and its source location, when available. |

With `--fix`, JSON and YAML include `runs[0].fixes` when repairs are applied. Both formats contain the same findings and aggregate a folder's findings in one report. Logs and debug output go to stderr. Check the exit status for failures before validation, such as authentication errors or invalid arguments. The structured report uses a SARIF-like layout.

## Exit codes and CI

| Code | Meaning |
| --- | --- |
| `0` | Validation passed; warnings alone do not fail the run. An empty folder scan also succeeds. |
| `1` | Validation errors, read/parse failures, authentication failures, or runtime failures. |
| `2` | Usage mistake, such as an unknown option, missing path, or unavailable explicit template version. |

Example CI steps, after configuring the intended CLI context and providing login secrets through the runner:

```sh
riti login --client-credentials
riti lint ./directory -ojson > lint-report.json
```

Let the validation command's nonzero status fail the job and upload the JSON report even when validation fails. For shell steps with several commands, use the CI runner's fail-on-error behavior. Do not add `|| true` if linting should gate the change. Use `-q -ojson` to generate a JSON report only when errors are found.

## Suppress a document diagnostic

Use the diagnostic code from `--verbose` text output or the `ruleId` in a JSON or YAML report. A line marker applies to the same line as the diagnostic. A file marker applies anywhere in that file. `riti lint` currently uses the legacy `occ:ignore` and `occ:ignore-file` comment markers shown below.

```yaml
metadata:
  name: MY_APP # occ:ignore name-invalid
```

```yaml
# occ:ignore-file location-not-found
apiVersion: openriti.dev/v1alpha1
kind: Component
```

These are suppression snippets, not complete resource definitions.

| Comment | Effect |
| --- | --- |
| `# occ:ignore <code>` | Suppress that code on the same line. |
| `# occ:ignore <code1>, <code2>` | Suppress several codes on that line. |
| `# occ:ignore` | Suppress all document diagnostics on that line. |
| `# occ:ignore-file <code>` | Suppress that code throughout the file. |
| `# occ:ignore-file` | Suppress all document diagnostics in the file. |

Codes can be separated by commas, whitespace, or semicolons; `all` means all codes. Markers must be YAML comments, not text inside a quoted value. Suppressed typo diagnostics are also excluded from corresponding rename repairs.

Suppression does not bypass authentication, file-read/YAML-parse failures, or the initial OpenRiti-file check. Do not assume these document markers suppress separate bundle-level pre-render/post-render findings. Prefer specific codes over silencing every finding.

### Common diagnostic codes

| Code or pattern | Meaning |
| --- | --- |
| `missing-apiVersion`, `invalid-apiVersion` | Missing or invalid API version in a selected document. |
| `missing-kind`, `unknown-kind` | Missing or unrecognized resource kind. |
| `missing-metadata-name`, `name-invalid`, `name-too-long` | Invalid resource name. |
| `unknown-metadata-field`, `unknown-field` | Field not declared by the resource schema. |
| `duplicate-key` | Repeated YAML mapping key. |
| `missing-ref-kind`, `unknown-ref-kind`, `missing-ref-name` | Invalid resource-reference structure. |
| `location-not-found` | Referenced resource name not found in the local lookup scope; a warning. |
| `invalid-integer`, `negative-value` | Invalid literal numeric parameter. |
| `consecutive-blank-lines` | Repeated blank lines. |
| `cel-parse-error`, `cel-type-error` | Invalid CEL syntax or incompatible types/fields. |
| `cel-unknown-name`, `cel-unknown-function` | Unknown CEL identifier or function. |
| `cel-schema-invalid`, `cel-env-error` | Problem preparing schema-aware CEL validation. |
| `missing-<path>`, `empty-<path>`, `invalid-<path>` | Missing, empty, or invalid schema field; the code includes its path. |
| `not-openchoreo` | Explicitly selected file lacks a supported OpenRiti or legacy OpenChoreo API declaration. |

This table lists common codes. Schema paths and rendering codes depend on the resource and rule involved.

## Validation before applying resources

```sh
riti apply -f ./directory/project.yaml
```

`riti apply` runs local lint preflight for regular local files with a recognized OpenRiti or legacy OpenChoreo API declaration before submitting resources to the control plane. It displays human-readable diagnostics. Validation errors exit with code 1 and block submission. Warnings allow apply to continue.

Preflight linting accepts legacy `openchoreo.dev` declarations, but apply rejects those resources with `unsupported apiVersion`. Change the API group to `openriti.dev` before applying them; passing lint does not make a legacy declaration eligible for apply.

Local lint preflight is skipped for directories, stdin (`-`), HTTP(S) URLs, other non-regular inputs, and regular files without a recognized API declaration. For example, `riti apply -f manifests/` does not lint the directory. Run `riti lint ./manifests/` separately before applying it. To lint streamed or remote YAML, save it to a regular local file with a recognized API declaration and run `riti lint <file>` before applying it.

### Skip the local lint preflight

Use `riti apply -f <file-path> --ignore-lint` to skip local lint checks for that apply.

```sh
riti apply -f ./directory/project.yaml --ignore-lint
```

Apply still requires authentication and parses the YAML before submission. The control plane can still reject the resource. To run pre-render and post-render checks separately, use `riti lint <folder>`.

## Worked examples with `sample-gitops`

These commands were run from the root of a temporary copy of `sample-gitops`. The Doclet Project has a misspelled `specc` field and extra blank lines, the document service uses port 80, and the collaboration workload uses `nginx` without a tag.

### Validate one file

```sh
riti lint ./namespaces/default/projects/doclet/project.yaml
```

```text
YAML VALIDATION
  WARN  project.yaml:12  Consecutive blank lines
  WARN  project.yaml:13  Consecutive blank lines
  WARN  project.yaml:14  Consecutive blank lines
  ERROR project.yaml:15  Unknown field "specc"
        Hint: Did you mean "spec"?

Validation failed: 1 error(s), 3 warning(s)
Hint: try 'riti lint -fix <folder path>'
```

### Identify and fix a misspelled field

In a separate copy of the Project file, change the top-level key from `metadata` to `metadxata`. The linter suggests the correct key. The missing-name error is a consequence of the typo because the name is nested under the misspelled key.

```sh
riti lint ./namespaces/default/projects/doclet/project.yaml
```

```text
YAML VALIDATION
  ERROR project.yaml:1  metadata.name is required
  WARN  project.yaml:12  Consecutive blank lines
  WARN  project.yaml:13  Consecutive blank lines
  ERROR project.yaml:3  Unknown field "metadxata"
        Hint: Did you mean "metadata"?

Validation failed: 2 error(s), 2 warning(s)
Hint: try 'riti lint -fix <folder path>'
```

Run `--fix` to apply the suggested rename and normalize the blank lines. The next validation pass confirms the Project is valid.

```sh
riti lint --fix ./namespaces/default/projects/doclet/project.yaml
```

```text
FIXES
  OK    project.yaml:3  fixed field metadxata "metadxata" -> "metadata"
  OK    project.yaml  normalized YAML formatting

Validation passed: 0 warning(s) (1 file(s) rewritten)
```

### Validate the directory recursively

Scan `namespaces/default` so the validation includes both project resources and platform definitions. This excerpt shows selected findings, the validation summary, and the timing breakdown. The invalid service port appears once under pre-render validation. The NATS replica limit is checked against the generated `Deployment/nats` under post-render validation. The summary is written to stdout and timing is written to stderr. File counts depend on the checkout, and timings vary by run.

```sh
riti lint --recursive ./namespaces/default
```

```text
PRE-RENDER VALIDATION
  ERROR component.yaml:35
        Demo service must use an unprivileged port (1024 or higher)
        Rule defined at: namespaces/default/platform/component-types/service.yaml:38
        Violating input: namespaces/default/projects/doclet/components/document-svc/component.yaml:35

…

POST-RENDER VALIDATION
  ERROR workload.yaml:11
        Deployment/collab-svc: container "main" uses image "nginx": specify an image tag, such as a version or latest, or an image digest
        Rule: built-in (image-latest)
        Affected Component: namespaces/default/projects/doclet/components/collab-svc/component.yaml:1
        Violating input: namespaces/default/projects/doclet/components/collab-svc/workload.yaml:11
        Hint: Specify an image tag, such as a version or latest, or an image digest

…

  ERROR message-broker.yaml:52
        ComponentType message-broker: Deployment/nats: Demo message broker must not exceed two replicas
        Rule defined at: namespaces/default/platform/component-types/message-broker.yaml:52
        Affected Component: namespaces/default/projects/doclet/components/nats/component.yaml:1

…

Validation failed: 5 file(s) with issues, 7 error(s), 3 warning(s) across 33 file(s)
Total validation time: 179ms (8 workers)
[scan 2ms | index 6ms | validate 171ms | print 52.958µs]
```

### Show only errors and skip post-render checks

Pre-render checks still run. Quiet mode suppresses warnings, progress, the summary, and timing output.

```sh
riti lint -q --run-render-validation=skip ./namespaces/default
```

```text
YAML VALIDATION
  ERROR project.yaml:15  Unknown field "specc"
        Hint: Did you mean "spec"?

PRE-RENDER VALIDATION
  ERROR component.yaml:35
        Demo service must use an unprivileged port (1024 or higher)
        Rule defined at: namespaces/default/platform/component-types/service.yaml:38
        Violating input: namespaces/default/projects/doclet/components/document-svc/component.yaml:35

  ERROR component.yaml:16
        Demo PostgreSQL must use port 5432
        Rule defined at: namespaces/default/platform/component-types/database.yaml:54
        Violating input: namespaces/default/projects/doclet/components/postgres/component.yaml:16
```

### Read a JSON report

```sh
riti lint ./namespaces/default/projects/doclet/project.yaml -ojson
```

One result from the captured report:

```json
{
  "ruleId": "unknown-field",
  "level": "error",
  "message": {
    "text": "unknown field: specc"
  },
  "locations": [
    {
      "physicalLocation": {
        "artifactLocation": {
          "uri": "./namespaces/default/projects/doclet/project.yaml"
        },
        "region": {
          "startLine": 15,
          "startColumn": 1
        }
      }
    }
  ],
  "suggestion": {
    "message": {
      "text": "Did you mean \"spec\"?"
    },
    "location": {
      "physicalLocation": {
        "artifactLocation": {
          "uri": "./namespaces/default/projects/doclet/project.yaml"
        },
        "region": {
          "startLine": 15,
          "startColumn": 1
        }
      }
    }
  }
}
```

### See why apply was blocked

The typo causes local preflight to exit with code 1 before submitting the Project. The output includes the diagnostic code, line, and column.

```sh
riti apply -f ./namespaces/default/projects/doclet/project.yaml
```

```text
YAML VALIDATION
  WARN  ./namespaces/default/projects/doclet/project.yaml:12:1 [consecutive-blank-lines]  consecutive blank lines
  WARN  ./namespaces/default/projects/doclet/project.yaml:13:1 [consecutive-blank-lines]  consecutive blank lines
  WARN  ./namespaces/default/projects/doclet/project.yaml:14:1 [consecutive-blank-lines]  consecutive blank lines
  ERROR ./namespaces/default/projects/doclet/project.yaml:15:1 [unknown-field]  unknown field: specc
        Hint: Did you mean "spec"?

Validation failed: 1 error(s), 3 warning(s)
Hint: try 'riti lint -fix ./namespaces/default/projects/doclet/project.yaml'
```

## Troubleshooting

| Problem | What to do |
| --- | --- |
| `riti` is not found | Add its directory to `PATH` or use the executable's absolute path. |
| Authentication is required | Run `riti login` with the same executable and intended context. |
| Folder needs `-b` or `-recursive` | Use `--batch` for one directory or `--recursive` for a tree. |
| No YAML files were found | Check the path, file extensions, and OpenRiti `apiVersion` declarations. |
| A reference exists but is reported missing | Include its local definition in the lookup scope; CLI linting does not consume the extension's cluster feeds. |
| Rendering cannot find a Workload or type | Scan a common parent containing the Component and its definitions/dependencies. |
| A template version is unavailable | Use a matching `riti` binary or remove the explicit `--template-version` flag to use the configured/default version. |
| JSON report is empty | Check stderr and the exit status for a failure before validation started. |
| Results differ from VS Code | Save files and compare template versions, dependency scope, cluster feeds, and whether rendering checks were enabled. |
