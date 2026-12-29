# Changelog

## Unreleased

The Windows installer. It comes out once it is signed.

### Added

- The Windows installer needs 64-bit Windows 10 version 1803 or later, Windows 11, or Windows Server 2019 or later. Rapid Bridge Setup adds a bank only over `https://`; the CLI still accepts `http://`, for test servers.
- The bridge runs as a Windows service. The Windows installer and Rapid Bridge Setup are in `installer/` and `setup-app/`. The service starts with Windows only when "Start Rapid Bridge when Windows starts" is ticked (off by default); signed-in users may start and stop it without administrator rights (`rapid-bridge installer startup`).
- The Windows program is called "Rapid Bridge" in the Start menu. Its window starts and stops the bridge, adds several banks at once, shows when each application's keys expire, and shows the fingerprint of each bank's keys. It opens without administrator rights; Windows asks for them once, at the first change that needs them. It needs Microsoft Edge WebView2, which is part of Windows 11.
- The Rapid directory gives each Rapid client its `client_id` on Rapid, the same at every bank, its `kind` (`file`, saved in Documents, or `installer`, a `.msi` or `.exe` Setup runs) and optional `instructions` shown after the download. Setup lists a kind it can't handle but offers no download for it. Optional `publisher`, `description`, `requirements` and `info_url` are shown on Setup's programs pages, which list programs in a section per publisher; Rara Labs' own are under "From Rara Labs", which says they're optional.
- Rapid Bridge Setup reads the Rapid directory (`pkg/directory`, `/api/v1/rapid-clients` and `/api/v1/banks`): Add application lists its programs, says when a bank doesn't offer one yet, and downloads one to Documents after a size and SHA-256 check, and Add banks lists its banks. A wrong entry in the directory is skipped; the rest of the list still shows. The installer .exe shows one window from Install to the end: it installs with a progress bar, then offers to add banks and an application, make its keys, and download it. Windows asks for administrator rights once, when Install is clicked. The installer, Setup and the Installed apps entry use the Rapid icon.
- Setup runs a Rapid client's installer (`kind: installer`), such as Rapid for Tally's. It checks the size and SHA-256, and that Rara Labs signed it, then runs a copy from a folder only administrators can write to. An installer that is changed or signed by anyone else is refused. One that isn't signed runs only after a warning, until Rara Labs has a code-signing certificate.
- An icon near the clock, for everyone who signs in, shows whether the bridge is running. Its menu opens the window and starts or stops the bridge. It sends a notification before an application's keys expire and when the bridge couldn't start. Each person can hide it.
- Uninstall, in Rapid Bridge's Settings or Windows' Installed apps, asks whether to delete the banks and private keys on the PC or keep them. A silent uninstall keeps them. Installed apps has an entry of its own, `RapidBridge`; Windows Installer's is hidden.

### Changed

- The service is stopped once the install has checked it, unless it starts with Windows. Programs, or Rapid Bridge Setup, start it when they need it.

### Fixed

- A failed or cancelled update puts the old version back, with its settings, and starts it again if it was running. Before, the old version was removed first and for good, so a failed update left no Rapid Bridge on the PC.
- A bridge that was running before an update, a change of settings or a repair is running afterwards. Before, it was left stopped unless it starts with Windows.
- An update or uninstall closes Rapid Bridge windows that are open. Before, one could stay open and go on running the old version.
- Another build of the same version replaces the installed one instead of being installed next to it. The installer's window offers Install again when its version is already installed.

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
- `rapid-bridge status [--json]`: the `GET /api/v1/setup` report without the service. Rapid Bridge Setup adds banks and applications and makes keys while the service is stopped this way. Both reports give each bank's public keys (`public_keys`).

### Fixed

- Private key files are written with mode 0600. Files made by an earlier version keep their mode, so run `chmod 600` on them.
- A bank's public keys are loaded again when their files change. Before, a running bridge kept the keys it first loaded until it restarted, so adding a bank again with new keys had no effect.
- Application keys are cached per key version. Before, a running bridge signed with the first version it loaded, whatever `X-Key-Version` said.
- Requests that arrive together no longer race on the key cache, which could stop the bridge.
- Missing or unreadable keys give 400 with the reason, and are looked for again on the next request.
