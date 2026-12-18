# Changelog

## Unreleased

### Upgrading

These change how an existing bridge behaves. Check them before you deploy.

- **Reply bodies from Rapid are no longer logged.** Only the status and size are logged, because error replies can hold account details. Set `BRIDGE_LOG_RAPID_RESPONSES=true` to log them as before. The compose files in `deployment/` set it.
- **Slugs are checked.** `X-Source-Slug`, `X-Destination-Slug`, `X-Key-Version` and the CLI's `--slug` must start with a letter or digit, contain only letters, digits, `.`, `_` and `-`, be at most 128 characters and not contain `..`. These values become folder names under `_rapid_bridge_data`; before, a header like `../../x` reached the file system. Requests with any other value now get 400. Rename any application or bank whose slug doesn't fit.
- **An unknown destination bank gets 400**, not 500.
- **Calls to Rapid time out after 120 seconds.** Before, they could wait forever.
- **Every CLI command reads `.env`** when there is one, to apply `BRIDGE_PROXY_URL`. An invalid `.env` (a `BRIDGE_ACCESS_KEY` shorter than 32 characters, one of the two TLS settings without the other, or a proxy that isn't `http://`, `https://` or `socks5://`) now stops every command, including `init app` and `init bank`.
- **`init app` and `init bank` exit with a non-zero code when they fail**, and print the error once. Before, some failures exited with 0.
- **`--json` and `--generate` / `--fetch` never prompt.** For an application or bank that already exists they fail unless `--new-keys` / `--overwrite` is given.
- **Go 1.24** is needed to build (the Docker image uses `golang:1.24`).

### Added

- Local mode (`BRIDGE_ACCESS_KEY`): serves programs on the same computer only, behind an access key, with optional HTTPS (`BRIDGE_TLS_CERT_FILE`, `BRIDGE_TLS_KEY_FILE`) and `GET /api/v1/setup`. `POST /api/v1/application/register` is off in local mode.
- `BRIDGE_PROXY_URL`, `BRIDGE_LOG_FILE` and `BRIDGE_LOG_RAPID_RESPONSES`.
- `--home` (or `RAPID_BRIDGE_HOME`) for the folder holding `.env` and `_rapid_bridge_data`.
- Flags to run `init app` and `init bank` without prompts, and `keys show`, which prints an application's public keys, fingerprint and upload links.
- `init bank --rapidUrl` takes the portal address on its own and fills in `/api/v1` and `/connect`.
- The bridge runs as a Windows service. The Windows installer and Rapid Bridge Setup are in `installer/` and `setup-app/`.
- `POST /api/v1/token`: the bridge gets the bank's access token with a client assertion signed by the program's Ed25519 key, so programs no longer need a client or account secret. Without `key_version` it signs with the newest key and falls back to the one before it while the bank doesn't know the newest yet. See the README.
- `rapid-bridge status [--json]`: the `GET /api/v1/setup` report without the service.

### Fixed

- Private key files are written with mode 0600.
- A bank's public keys are loaded again when their files change. Before, a running bridge kept the keys it first loaded until it restarted, so adding a bank again with new keys had no effect.
- Bank keys loaded into the cache no longer race with requests that read them.
