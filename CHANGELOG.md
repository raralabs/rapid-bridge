# Changelog

## 1.5.0

The server and command line.

### Upgrading

These change how an existing bridge behaves. Check them before you deploy.

- **Full replies from Rapid are no longer logged.** The status and size are logged, and for an error reply its message. Set `BRIDGE_LOG_RAPID_RESPONSES=true` to log full replies as before. The compose files in `deployment/` set it.
- **Slugs are checked.** `X-Source-Slug`, `X-Destination-Slug`, `X-Key-Version` and the CLI's `--slug` must start with a letter or digit, contain only letters, digits, `.`, `_` and `-`, be at most 128 characters and not contain `..`. These values become folder names under `_rapid_bridge_data`; before, a header like `../../x` reached the file system. Requests with any other value now get 400. Rename any application or bank whose slug doesn't fit.
- **An unknown destination bank gets 400** with a message. Before, the bridge dropped the connection.
- **Calls to Rapid time out after 120 seconds.** Before, they could wait forever.
- **Every CLI command reads `.env`** when there is one, to apply `BRIDGE_PROXY_URL`. An invalid `.env` (a `BRIDGE_ACCESS_KEY` shorter than 32 characters, one of the two TLS settings without the other, or a proxy that isn't `http://`, `https://` or `socks5://`) now stops every command, including `init app` and `init bank`.
- **`init app` and `init bank` exit with a non-zero code when they fail**, and print the error once. Before, some failures exited with 0.
- **`--json` and `--generate` / `--fetch` never prompt.** For an application or bank that already exists they fail unless `--new-keys` / `--overwrite` is given.
- **Go 1.26.12** or later is needed to build (the Docker image uses `golang:1.26`). This and newer `echo`, `x/net` and `mapstructure` fix the known vulnerabilities `govulncheck` found.

### Added

- `BRIDGE_ACCESS_KEY`: when set, every request must send the key. It also turns off CORS and `POST /api/v1/application/register`, and turns on `GET /api/v1/setup`.
- `BRIDGE_TLS_CERT_FILE` and `BRIDGE_TLS_KEY_FILE`, to serve HTTPS.
- `BRIDGE_PROXY_URL`, `BRIDGE_LOG_FILE` and `BRIDGE_LOG_RAPID_RESPONSES`.
- `--home` (or `RAPID_BRIDGE_HOME`) for the folder holding `.env` and `_rapid_bridge_data`.
- Flags to run `init app` and `init bank` without prompts, and `keys show`, which prints an application's public keys, fingerprint and upload links. `init app` prints the same when it finishes.
- `init bank --rapidUrl` takes the portal address on its own and fills in `/api/v1` and `/connect`.
- `POST /api/v1/token`: the bridge gets the bank's access token with a client assertion signed by the program's Ed25519 key, so programs no longer need a client or account secret. Without `key_version` it signs with the newest key and falls back to the one before it while the bank doesn't know the newest yet. See `docs/access-key-api.md`.
- `POST /api/v1/token` and `POST /api/v1/accounts` exist only when an access key is set, and need a bank whose Rapid accepts client assertions.
- `POST /api/v1/token` takes `grant_type`: `client_credentials` (the default, as before), `authorization_code` (`code`, `redirect_uri`, `code_verifier`) and `refresh_token` (`refresh_token`, optional `scope`). The two new grants sign with the application kid `application/<client_id>/sig/<key_version>` and take no `account_no`; the program runs the browser part of the flow itself.
- `POST /api/v1/accounts`: the accounts a business has linked to an application at one bank, with the reply decrypted.
- `POST /api/v1/token` and `POST /api/v1/accounts` take an optional `slug`: the application's slug in this bridge, whose keys are used, when it isn't the `client_id`.
- `rapid-bridge status [--json]`: the `GET /api/v1/setup` report without the service. Both reports give each bank's public keys (`public_keys`).

### Fixed

- Private key files are written with mode 0600. Files made by an earlier version keep their mode, so run `chmod 600` on them.
- A bank's public keys are loaded again when their files change. Before, a running bridge kept the keys it first loaded until it restarted, so adding a bank again with new keys had no effect.
- Application keys are cached per key version. Before, a running bridge signed with the first version it loaded, whatever `X-Key-Version` said.
- Requests that arrive together no longer race on the key cache, which could stop the bridge.
- Missing or unreadable keys give 400 with the reason, and are looked for again on the next request.
