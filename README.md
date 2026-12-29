# Rapid Bridge Service Documentation

Rapid Bridge is a cryptographic proxy designed to facilitate secure, authenticated, and verifiable communication between a bank's internal systems (Rapid) and trusted third-party services. It removes the burden of implementing complex security protocols, ensuring sensitive data is protected in transit and accessible only to authorized parties.

## Project Purpose

The primary purpose of Rapid Bridge is to solve the challenge of secure and authenticated communication between third-party applications and bank Rapid. It acts as a intermediary, handling all cryptographic operations to ensure:
 
- **Data Protection**: Sensitive data remains encrypted while in transit.
- **Authentication**: Only authorized parties can send or receive information.
- **Verification**: Data origin and integrity are guaranteed.

## Core Functionality

- **Secure Message Relay**: Rapid Bridge receives plaintext requests from trusted third-party services, then signs and encrypts them before forwarding them to the bank's Rapid system. It performs the reverse operation for responses, decrypting and verifying them before returning plaintext to the requester.
- **End-to-End Security**: All data passing through the bridge is both encrypted and digitally signed, ensuring both privacy and authenticity.
- **Automated Cryptography**: The bridge transparently handles all cryptographic operations, including encryption, decryption, signing, and verification.

## Use Cases

- **Banking Integrations**: Integrating with new banks becomes effortless, streamlining the process without exposing sensitive infrastructure or cryptographic keys.
- **Regulated Data Exchange**: Ideal for any scenario where regulated or sensitive data must be exchanged between a secure backend and external services, with strong guarantees of privacy, authenticity, and integrity.
- **Simplified Security for Partners**: Third-party developers can interact with the bridge using simple, plaintext JSON APIs, as the bridge manages all underlying security requirements.

## Key Features

- **Encryption**: All data in transit is encrypted, ensuring only the intended recipient can read it.
- **Digital Signatures**: Requests are digitally signed to prove their origin and prevent tampering.
- **Signature Verification**: All responses are verified to ensure they originate from a trusted source.
- **Transparent Security**: Clients interact with the bridge using simple, plaintext JSON, with all cryptographic operations handled internally.
- **Extensible API**: The bridge exposes a set of RESTful endpoints for common banking operations (e.g., balance, statement, payment initiation/approval).

## Service Usage

Third-party services interact with Rapid Bridge by sending HTTP POST requests to specific API endpoints. The bridge handles all security, meaning clients only need to send and receive JSON payloads. The bridge then communicates securely with the bank's Rapid system, returning decrypted and verified responses to the client.

## API Documentation

### Base URL
```
/api/v1/resource
```

### Endpoints
- `POST /api/v1/resource/balance`
- `POST /api/v1/resource/statement`

### Request Body
```json
{
  "Message": "ISO20022 XML MESSAGE PAYLOAD"
}
```

### Access tokens: `POST /api/v1/token`

Only in [local mode](#local-mode). Without an access key this route doesn't exist, because the bridge signs the request itself and anyone who can reach it would get a token. The bank's Rapid must accept client assertions.

The bridge gets the bank's access token for a program, so the program holds no client or account secret. It signs a client assertion (RFC 7523) with the Ed25519 key of the program's client ID and sends it to the bank's token endpoint, `<rapid_url>/oauth/token`.

```json
{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "account_no": "0012345678", "key_version": "optional"}
```

The assertion:

- header `{"alg": "EdDSA", "typ": "JWT", "kid": "application/<client_id>/account/<account_no>/sig/<key_version>"}`
- claims `iss` and `sub` = client_id, `aud` = the token endpoint, a random `jti`, `iat`, and `exp` = `iat` + 60 seconds.

The bridge posts `grant_type=client_credentials`, `client_id`, `account_no`, `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer` and `client_assertion`.

#### Other grants: `authorization_code` and `refresh_token`

Without `grant_type`, the request is `client_credentials` as above. A program whose user approves access at the bank in the browser sends `grant_type` too:

```json
{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "grant_type": "authorization_code",
 "code": "<from the redirect>", "redirect_uri": "<as sent to the bank>", "code_verifier": "<PKCE verifier>"}
```

```json
{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "grant_type": "refresh_token",
 "refresh_token": "<the refresh token>", "scope": "optional"}
```

- The program runs the browser part itself. It sends the user to the bank's authorization endpoint with `response_type=code`, its `client_id`, `redirect_uri`, `scope`, `state`, `account_no` and a PKCE `S256` challenge, and it receives the code at its `redirect_uri`. The bank requires PKCE, so `code_verifier` is required here: 43 to 128 characters (RFC 7636).
- These grants take no `account_no`, because the user picks the account at the bank. The assertion's kid is the application kid `application/<client_id>/sig/<key_version>`. The bank accepts an account kid only for `client_credentials`, and the application kid only for these two grants.
- The bridge posts the grant's fields, `client_id`, `client_assertion_type` and `client_assertion`. The reply is the bank's, with `refresh_token` when the bank issues one (it does when the `offline` scope is granted). The bridge stores no tokens. When a refresh returns a new refresh token, the program must keep the new one and drop the old one.
- Key fallback works as above. Trying the older key after `invalid_client` is safe, because the bank authenticates the client before it reads the code or refresh token, so a refused request uses up neither.
- A field that belongs to another grant gets `400 invalid_request`. An unknown `grant_type` gets `400 unsupported_grant_type`.

Which key signs:
- Without `key_version`, the newest key signs. If the bank answers `invalid_client` (400 or 401) and there is an older key, the bridge tries the key before it, and keeps skipping the refused key for that bank, client and account for 10 minutes. This covers the time between making new keys and uploading them.
- With `key_version`, only that key is tried.

The reply is the bank's status and JSON, with `key_version` added (also in the `X-Key-Version` header). When the bridge can't ask the bank, it replies `{"error", "error_description"}`:

| Status | `error` | When |
|---|---|---|
| 400 | `invalid_request` | a field is missing or not valid |
| 404 | `unknown_bank` | the bank is not set up in this bridge |
| 404 | `unknown_client` | no keys for that `slug` (or client ID, without `slug`), or no such key version |
| 502 | `bank_unreachable` | the token endpoint didn't answer |
| 500 | `server_error` | the key could not be read |

The bridge finds the application's keys by its slug, the one given to `rapid-bridge init app --slug`. When that isn't the client ID, send it as `slug`, with any grant:

```json
{"bank": "abcbank", "client_id": "a1B2c3D4e5F6g7H", "slug": "my-app", "account_no": "0012345678"}
```

Without `slug`, the bridge uses `client_id` as the slug. The bank only ever gets the client ID.

### A business's accounts: `POST /api/v1/accounts`

Only in [local mode](#local-mode), for the same reason. The bank's Rapid must have `/linked-accounts`.

The accounts a business has linked to an application at one bank. The program asks once per bank, so one bank failing doesn't stop the others.

```json
{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "pan": "123456789", "key_version": "01M9YR0Y4EQS5Z8MZ2MYVQKHW4"}
```

All four fields are required. `slug` is optional, as for `/api/v1/token`. `pan` is exactly 9 digits. Only `key_version` signs; there is no fallback to another version, so the program picks the version and tries the one before it itself.

The bridge posts a form to the bank's `<rapid_url>/linked-accounts` with `client_id`, `business_pan`, `key_version` and a client assertion signed with that key version: kid `application/<client_id>/business/<business_pan>/sig/<key_version>`, so the signature covers the PAN, `aud` = that address and a new `jti` each call (`internal/service/accounts.wire.go`). The bank lists the business's accounts that have this key version, with `business_name`, each account's link `status` (`APPROVED`, `NOT_APPROVED`, `SUSPENDED`) and `key_valid_until`. Its errors have an `error_code`: `invalid_request` (400), `unknown_key` (401, try the previous key version), `invalid_assertion` (401) or `key_business_mismatch` (403, a wrong PAN or another business's key).

`GET /api/v1/setup` lists `"accounts"` in `features` on bridges that have this endpoint.

The reply is the bank's status and JSON. When the bank encrypts its reply (Rapid's `{"message", "signature"}` envelope, as for `/resource`), the bridge checks the bank's signature, decrypts it with the key version's RSA key, and returns the plain JSON with `X-Rapid-Encrypted: true`. `X-Key-Version` names the key that signed. When the bridge can't ask the bank or read its reply, it replies `{"error", "error_description"}` with the codes of `/api/v1/token`, plus:

| Status | `error` | When |
|---|---|---|
| 502 | `bank_error` | the reply wasn't JSON, was over 1 MB, or its signature or encryption was wrong |

### Required Headers
- `X-Source-Slug`: This header identifies the originating third-party service that is sending the request to Rapid Bridge. It's a unique identifier (slug) for the application or system making the call. This helps Rapid Bridge determine which application's cryptographic configuration to use for signing the outgoing request to Rapid.
- `X-Destination-Slug`: This header specifies the intended recipient bank. It's a unique identifier (slug) for the bank. Rapid Bridge uses this to look up the correct public keys for encryption and verification when communicating with the Bank Rapid system.
- `X-Key-Version`: This header indicates the version of the cryptographic keys being used for the current communication. In a system where keys might be rotated or updated over time, this version allows Rapid Bridge to select the correct key pair for encryption, decryption, signing, and verification, ensuring that the correct and current security protocols are applied.

## Rapid Bridge CLI Documentation

The Rapid Bridge CLI is a command-line tool designed for initializing and managing application and bank cryptographic configurations for the Rapid Bridge backend.

### Building the CLI

To build the CLI tool yourself, simply run:

```bash
go build -o rapid-bridge ./cmd/main.go
```

This command will produce the `rapid-bridge` executable for CLI operations.

### Usage

```bash
rapid-bridge init [app|bank|server] [flags]
```

## Commands

### 1. init app

Initializes an application configuration.

**Usage:**
```bash
rapid-bridge init app --slug <application-slug>
```

**Required Flags:**
- `--slug`: The unique identifier for the application.

**Workflow:**
1. Checks if the application is already registered.
2. If registered, prompts whether to re-initialize.
3. Prompts to either:
    - Generate a new key pair (RSA and Ed25519), or
    - Use your own existing key pair (prompts for file paths).
4. Stores key files and configuration under `_rapid_bridge_data/application/<slug>/<ulid>/`.
5. Updates the CLI configuration and saves it to disk.

**Interactive Prompts:**
- Choice to re-initialize if already registered.
- Choice to generate or provide keys.
- If providing keys, prompts for file paths to RSA and Ed25519 public/private keys.

**Optional Flags (to run without prompts):**
- `--generate`: generate a new key pair without asking.
- `--new-keys`: make a new key version for an application that already has keys, without asking.
- `--valid-days <1-365>`: validity of both new keys. Without it, RSA keys are valid for 90 days and Ed25519 keys for 365. The Rapid portal accepts up to one year.
- `--json`: print only a JSON object on stdout: `slug`, `key_version`, `rsa_keys_valid_until`, `ed25519_keys_valid_until`, `rsa_public_key` and `ed25519_public_key` (PEM), `valid_until`, `fingerprint` and `upload_links`, one `{bank, url}` per bank set up here (see [Uploading keys](#uploading-keys)). On failure it prints `{"error": "..."}`. The exit code is non-zero on failure either way. `--json` needs `--generate`, and for an application that already has keys, `--new-keys`; the command fails rather than prompt.

```bash
rapid-bridge init app --slug dummy-app --generate --new-keys --valid-days 365 --json
```

An application doesn't belong to a bank. It can call any bank whose portal has its public keys. When it finishes, `init app` prints an upload link for each bank set up here, the fingerprint, and the keys to enter by hand where the portal doesn't have the page the link opens.

Older key versions stay on disk and keep working: requests that send an older `X-Key-Version` are signed with that version's keys. Send the new version only after its public keys have been uploaded to the portal.

### keys show

Prints the upload links, fingerprint and public keys of an application's newest keys again, as `init app` does after making them. Use it after adding a bank.

```bash
rapid-bridge keys show --slug dummy-app
rapid-bridge keys show --slug dummy-app --bank abcBank --json
```

- `--bank <bank-slug>`: show only this bank's link. Without it, every bank set up here gets one.
- `--json`: the same object as `init app --json`.

### Uploading keys

Each bank an application calls needs the application's public keys before it accepts requests signed with them. A bank's upload link opens the portal's Upload Keys page with the keys filled in:

```
https://<portal>/dashboard/upload-keys?app=<slug>&v=<key version>&until=<YYYY-MM-DD, UTC>&ed=<key>&rsa=<key>
```

`<portal>` is scheme and host of the bank's `--rapidUrl`. Each key is its DER bytes in unpadded base64url. The user logs in, chooses the business, and installs the keys on the application or on one or more of its linked accounts.

The fingerprint lets the user check that the portal got the same keys. The portal computes the same value: SHA-256 of these five lines, each ending in `\n`, then the first 80 bits in Crockford base32, in groups of four, for example `GWCA-PAB1-HDRV-GQKF`.

```
key_version=<key version>
ed25519_public_key=<ED25519 key DER, standard base64>
ed25519_key_valid_until=<until>T00:00:00Z
rsa_public_key=<RSA key DER, standard base64>
rsa_key_valid_until=<until>T00:00:00Z
```

`<until>` is the date in the link, the UTC date of the earlier of the two keys' expiry. The portal sends a date as midnight UTC. The portal's upload page shows the same fingerprint. Rapid Bridge Setup shows the same link and fingerprint; both use `pkg/keyupload`.

Rapid Bridge also shows a fingerprint of the public keys it received from a bank, for the customer to compare with one the bank gives them. A bank computes it the same way, from these two lines, each ending in `\n`:

```
ed25519_public_key=<ED25519 key DER, standard base64>
rsa_public_key=<RSA key DER, standard base64>
```

### 2. init bank

Initializes a bank configuration.

**Usage:**
```bash
rapid-bridge init bank --slug <bank-slug> --rapidUrl <rapid-url> --rapidAPIUrl <rapid-api-url>
```
Example:
```
rapid-bridge init bank --slug abcBank --rapidUrl https://portal.bankabc.rapidlinks.io/api/v1 --rapidAPIUrl https://portal.bankabc.rapidlinks.io/connect
```

**Required Flags:**
- `--slug`: The unique identifier for the bank.
- `--rapidUrl`: The Rapid public portal URL. A URL with no path, such as `https://portal.bankabc.rapidlinks.io`, is taken as the portal address: the bridge uses `/api/v1` on it, and `/connect` for `--rapidAPIUrl` unless that is given.
- `--rapidAPIUrl`: The Rapid API URL.

**Workflow:**
1. Checks if the bank is already registered.
2. If registered, prompts whether to re-initialize.
3. Prompts to either:
    - Fetch the bank's public keys from the Rapid Bridge service, or
    - Provide your own public key files (prompts for file paths).
4. Stores key files and configuration under `_rapid_bridge_data/bank/<slug>/`.
5. Updates the CLI configuration and saves it to disk.

**Interactive Prompts:**
- Choice to re-initialize if already registered.
- Choice to fetch or provide keys.
- If providing keys, prompts for file paths to RSA and Ed25519 public keys.

**Optional Flags (to run without prompts):**
- `--fetch`: fetch the bank's public keys without asking.
- `--overwrite`: replace the URLs and keys of a bank that is already set up, without asking.
- `--json`: print only a JSON object on stdout: `slug`, `rapid_url`, `rapid_api_url` and `token_url`, or `{"error": "..."}`. It needs `--fetch`, and for a bank already set up, `--overwrite`; the command fails rather than prompt.

### 3. init server

Starts the bridge server.

**Usage:**
```bash
rapid-bridge init server
```

The server reads `.env` (see below) and `_rapid_bridge_data`. It exits with an error if the port is already in use or the TLS certificate can't be read. Ctrl+C stops it cleanly. On Windows it can also run as a service: when the Service Control Manager starts it, it reports its state and stops on Stop and Shutdown. Pass `--home` so the service finds its files.

## General Notes

- All commands support the `--help` flag for more information.
- Configuration and key files are stored under the `_rapid_bridge_data` directory.
- Without the optional flags, the initialization commands are interactive and prompt for input.
- `--home <folder>` (or the `RAPID_BRIDGE_HOME` environment variable) makes any command use `.env` and `_rapid_bridge_data` in that folder instead of the current one.
- Slugs and key versions may contain only letters, digits, `.`, `_` and `-`. They become folder names, so the bridge refuses anything else, in headers and in `--slug`.

## CLI Environment Requirements

To use the Rapid Bridge CLI, ensure the following environment is set up:

### .env file
A `.env` file must be present in the same directory as the `rapid-bridge` executable. This file must contain the `SERVER_PORT` variable, for example:

```env
SERVER_PORT=:8080
```

`SERVER_PORT=:8080` listens on every network interface. `SERVER_PORT=127.0.0.1:8080` accepts connections from this machine only.

These settings are optional. Leaving them out keeps the original behaviour. They can also be set as environment variables.

| Setting | Effect |
|---|---|
| `BRIDGE_PROXY_URL` | Proxy for calls to Rapid: `http://`, `https://` or `socks5://`, e.g. `http://proxy.example.com:8080` or `http://user:password@host:port`. Without it, the `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` environment variables apply. Proxies that need a Windows (NTLM) sign-in are not supported. |
| `BRIDGE_LOG_FILE` | Write the server log to this file instead of the console. It is rotated at 10 MB, keeping 5 old files. |
| `BRIDGE_LOG_RAPID_RESPONSES` | `true` logs the full body of every reply from Rapid. Off by default, when only the status and size are logged, because replies hold account details. |
| `BRIDGE_TLS_CERT_FILE`, `BRIDGE_TLS_KEY_FILE` | Serve HTTPS with this certificate and key. The Windows installer makes a self-signed one for 127.0.0.1. Set both or neither. |
| `BRIDGE_ACCESS_KEY` | Turns on local mode (below). At least 32 characters; use letters and digits only, because `#` starts a comment in `.env`. |

### Local mode

Local mode is for a bridge that serves programs on the same computer, such as a spreadsheet or a desktop accounting program. Turn it on by setting `BRIDGE_ACCESS_KEY`, and set `SERVER_PORT` to `127.0.0.1:<port>`.

In local mode:
- Every request must send the key in the `X-Bridge-Access-Key` header. This applies to all routes, including `/swagger`. The header is never forwarded to Rapid.
- `POST /api/v1/application/register` is off: a program holding the access key could otherwise make keys and change `core.json`. Add applications with `rapid-bridge init app` (or Rapid Bridge Setup on Windows).
- CORS is off, so web pages can't call the bridge from a browser.
- `POST /api/v1/token` and `POST /api/v1/accounts` are on. They exist only in local mode.
- Only `Authorization`, `Content-Type`, `Accept`, `X-Request-Id`, `X-Source-Slug`, `X-Destination-Slug` and `X-Key-Version` are forwarded to Rapid.
- `rapid-bridge status [--json]` prints the same report as `GET /api/v1/setup`, read from the data folder, so it works while the service is stopped. Rapid Bridge Setup uses it.
- `GET /api/v1/setup` reports what has been set up in this bridge. For each bank it lists the URLs, the token URL, and its public keys (`public_keys`, with the date they were saved here) once they have been fetched. For each application it lists the current key version, its validity and every key version with private keys on disk. It contains no secrets or private keys, and it reads the files on every call, so changes made with the CLI show up without a restart.

With HTTPS on as well, a program that takes over the port while the bridge is stopped can't pose as the bridge, because it doesn't have the certificate's key.

Who can call the bridge is decided by who can read the access key. The Windows installer publishes it in `HKLM\SOFTWARE\RapidBridge`, which every user of the PC can read, and adds the certificate to the machine's trusted roots, so every user and program on that PC can use the bridge with the applications set up in it. Install it only on PCs whose users may all use those applications.

### _rapid_bridge_data folder
A folder named `_rapid_bridge_data` must exist in the same directory as the `rapid-bridge` executable.

Inside the `_rapid_bridge_data` folder, there must be a `core.json` file.

The `core.json` file must contain the `"rapid_links_url"` key, for example:

```json
{
  "rapid_links_url": "http://localhost:9000/rapid-links"
}
```

For further details, run any command with the `--help` flag or refer to the source code in the `cmd/cli` and `cmd/server` directories.