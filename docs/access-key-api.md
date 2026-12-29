# Endpoints that need an access key

These endpoints exist only when `BRIDGE_ACCESS_KEY` is set (see the [README](../README.md#access-key)). The bridge signs these requests with the application's own key, so without an access key anyone who can reach the bridge could get a token.

With an access key set, the bridge forwards only these headers to the bank: `Authorization`, `Content-Type`, `Accept`, `X-Request-Id`, `X-Source-Slug`, `X-Destination-Slug` and `X-Key-Version`. It never forwards the access key.

**`/token` and `/accounts` need support on the bank's side that isn't released yet.** The bank's Rapid must accept client assertions and have `/linked-accounts`.

## What is set up: `GET /api/v1/setup`

Lists the banks and applications in this bridge. For each bank: the URLs, the token URL and its public keys. For each application: the current key version, its validity and every key version with private keys on disk. It holds no secrets or private keys. It reads the files on every call, so changes made with the CLI show up without a restart.

`rapid-bridge status --json` prints the same report without the server running.

## Access tokens: `POST /api/v1/token`

The bridge gets the bank's access token for a program, so the program holds no client or account secret. It signs a client assertion (RFC 7523) with the Ed25519 key of the program's client ID and sends it to the bank's token endpoint, `<rapid_url>/oauth/token`.

```json
{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "account_no": "0012345678", "key_version": "optional"}
```

The assertion:

- header `{"alg": "EdDSA", "typ": "JWT", "kid": "application/<client_id>/account/<account_no>/sig/<key_version>"}`
- claims `iss` and `sub` = client_id, `aud` = the token endpoint, a random `jti`, `iat`, and `exp` = `iat` + 60 seconds.

The bridge posts `grant_type=client_credentials`, `client_id`, `account_no`, `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer` and `client_assertion`.

### Other grants: `authorization_code` and `refresh_token`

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

## A business's accounts: `POST /api/v1/accounts`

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
