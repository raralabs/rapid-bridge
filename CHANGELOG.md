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
- The bridge runs as a Windows service. The Windows installer and Rapid Bridge Setup are in `installer/` and `setup-app/`. The service starts with Windows only when "Start Rapid Bridge when Windows starts" is ticked (off by default); signed-in users may start and stop it without administrator rights (`rapid-bridge installer startup`).
- `POST /api/v1/token`: the bridge gets the bank's access token with a client assertion signed by the program's Ed25519 key, so programs no longer need a client or account secret. Without `key_version` it signs with the newest key and falls back to the one before it while the bank doesn't know the newest yet. See the README.
- `POST /api/v1/token` takes `grant_type`: `client_credentials` (the default, as before), `authorization_code` (`code`, `redirect_uri`, `code_verifier`) and `refresh_token` (`refresh_token`, optional `scope`). The two new grants sign with the application kid `application/<client_id>/sig/<key_version>` and take no `account_no`; the program runs the browser part of the flow itself.
- `rapid-bridge status [--json]`: the `GET /api/v1/setup` report without the service. Rapid Bridge Setup reads its status this way, so it adds banks and applications and makes keys while the service is stopped.
- The Rapid directory gives each Rapid client its `client_id` on Rapid, the same at every bank, its `kind` (`file`, saved in Documents, or `installer`, a signed `.msi` or `.exe` not run yet) and optional `instructions` shown after the download. Setup lists a kind it can't handle but offers no download for it. Optional `publisher`, `description`, `requirements` and `info_url` are shown on Setup's programs pages, which list programs in a section per publisher; Rara Labs' own are under "From Rara Labs", which says they're optional.
- Rapid Bridge Setup reads the Rapid directory (`pkg/directory`, `/api/v1/rapid-clients` and `/api/v1/banks`): Rapid clients… lists programs from Rara Labs and downloads one to Documents after a size and SHA-256 check, and Add a bank offers the banks in a drop-down. The installer .exe shows one window, Setup's, from Install to the end: Setup installs the MSI with Windows Installer's screens off and a progress bar of its own (`--install`). After a new install, the wizard asks which programs will use Rapid Bridge (none need be ticked) and, once one is ticked, where to save it (Documents unless changed), adds the bank (or skips it), makes each program's keys with its client ID as the application slug, opens Upload keys for each, and downloads and checks the programs. The .exe starts without administrator rights and asks for them once. Once the window closes, it saves the downloads as the person signed in and opens the ones ticked (`pkg/handoff`). The installer, Setup and the Installed apps entry use the Rapid icon.

### Changed

- The service is stopped once the install has checked it, unless it starts with Windows. Programs, or Rapid Bridge Setup, start it when they need it.

### Fixed

- Private key files are written with mode 0600.
- A bank's public keys are loaded again when their files change. Before, a running bridge kept the keys it first loaded until it restarted, so adding a bank again with new keys had no effect.
- Bank keys loaded into the cache no longer race with requests that read them.
