# Language server

Build the unified executable with `make go.build.riti` or `go build -o riti ./cmd/riti`.

Authenticate with `riti login`, then start the server with `riti lsp --stdio`.
Editors should launch `riti` with arguments `["lsp", "--stdio"]`.
The standalone `openchoreo-lsp` entry point has been removed.

LSP startup and `riti lint` use the existing CLI authentication check and token refresh. Missing or unrefreshable credentials require `riti login`; login is never launched automatically. Existing security-disabled environments remain supported. Help and the root `riti version` command do not require authentication.

Logs default to stderr; use `--log-level` and `--log-file` to configure them. Stdout carries only JSON-RPC messages. `--clientProcessId` remains accepted for client compatibility.

Implementations remain separate under `tools/language-server/lsp` and `tools/language-server/lint`.
