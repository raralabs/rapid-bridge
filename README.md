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
rapid-bridge keys show [flags]
rapid-bridge status [flags]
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
6. Prints the key version, expiry date and public keys.

**Interactive Prompts:**
- Choice to re-initialize if already registered.
- Choice to generate or provide keys.
- If providing keys, prompts for file paths to RSA and Ed25519 public/private keys.

**Next step:** in the portal of each bank the application will call, open the application, choose Upload Keys, and enter the key version, expiry date and both public keys. The bank refuses requests signed with keys it doesn't have.

**Without prompts:**
```bash
rapid-bridge init app --slug <application-slug> --generate --valid-days 365
```
Add `--new-keys` to make a new key version for an application that already has keys, and `--json` for output a script can read.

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
- `--rapidUrl`: The Rapid public portal URL.

**Optional Flags:**
- `--rapidAPIUrl`: The Rapid API URL. You can leave it out if `--rapidUrl` is only the portal's address, such as `https://portal.bankabc.rapidlinks.io`. The bridge then adds `/api/v1` and `/connect` itself.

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

**Without prompts:**
```bash
rapid-bridge init bank --slug <bank-slug> --rapidUrl <portal-address> --fetch
```
Add `--overwrite` to replace a bank that is already set up, and `--json` for output a script can read.

### 3. init server

Starts the Rapid Bridge server.

**Usage:**
```bash
rapid-bridge init server
```

The server reads `.env` and `_rapid_bridge_data`, described below. Press Ctrl+C to stop it.

### 4. keys show

Prints an application's newest public keys again.

**Usage:**
```bash
rapid-bridge keys show --slug <application-slug>
```

### 5. status

Lists the banks and applications set up in this bridge.

**Usage:**
```bash
rapid-bridge status
```

## General Notes

- All commands support the `--help` flag for more information.
- Configuration and key files are stored under the `_rapid_bridge_data` directory.
- Slugs and key versions may contain only letters, digits, `.`, `_` and `-`, and must start with a letter or digit.
- Commands use `.env` and `_rapid_bridge_data` in the current folder. Use `--home <folder>` for another one.

## CLI Environment Requirements

To use the Rapid Bridge CLI, ensure the following environment is set up:

### .env file
A `.env` file must be present in the folder you run `rapid-bridge` from. This file must contain the `SERVER_PORT` variable, for example:

```env
SERVER_PORT=:8080
```

`:8080` accepts connections from other machines. To accept them only from the same machine, use `127.0.0.1:8080`.

**Optional settings:**

| Setting | What it does |
|---|---|
| `BRIDGE_PROXY_URL` | Proxy for calls to the bank, such as `http://proxy.example.com:8080` |
| `BRIDGE_LOG_FILE` | Writes the server log to this file instead of the console |
| `BRIDGE_LOG_RAPID_RESPONSES` | `true` logs full replies from the bank. They can hold account details |
| `BRIDGE_TLS_CERT_FILE`, `BRIDGE_TLS_KEY_FILE` | Serves HTTPS with this certificate and key. Set both or neither |
| `BRIDGE_ACCESS_KEY` | Callers must send this key. See below |

### Access key

By default, the bridge accepts requests from anyone who can reach it, so keep it on a private network. To accept only callers that have a key, set `BRIDGE_ACCESS_KEY` to at least 32 letters and digits.

Every request must then send the key in the `X-Bridge-Access-Key` header, or it gets error 401. Existing callers need the header too, so add it to them before you set the key.

Setting the key also:
- stops web pages from calling the bridge directly from a browser
- turns off `POST /api/v1/application/register`, so add applications with `init app`
- turns on [three more endpoints](docs/access-key-api.md)

### _rapid_bridge_data folder
A folder named `_rapid_bridge_data` must exist in the folder you run `rapid-bridge` from.

Inside the `_rapid_bridge_data` folder, there must be a `core.json` file.

The `core.json` file must contain the `"rapid_links_url"` key. Leave it empty, so each request goes to its own bank:

```json
{
  "rapid_links_url": ""
}
```

If you set an address here, requests for every bank go to it. Use that only for testing.

For further details, run any command with the `--help` flag or refer to the source code in the `cmd/cli` and `cmd/server` directories.