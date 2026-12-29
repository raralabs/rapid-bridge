# Rapid Bridge Setup

The Windows program people see as "Rapid Bridge". It starts and stops the bridge installed on the same PC, adds banks and applications, and makes the application keys to upload to each bank's portal. The MSI installs it as `RapidBridgeSetup.exe` next to `rapid-bridge.exe` and adds "Rapid Bridge" to the Start menu. The installer's window is the same program.

It doesn't do any cryptography itself. It runs the bridge's own commands and reads the bridge's report:

| Action | Bridge command |
|---|---|
| Add a bank | `init bank --slug <code> --rapidUrl https://<portal>/api/v1 --rapidAPIUrl https://<portal>/connect --fetch --overwrite --json` |
| Add an application | `init app --slug <slug> --generate --valid-days <n> --json` |
| Renew keys | `init app --slug <slug> --generate --new-keys --valid-days <n> --json` |
| Show what is set up | `GET /api/v1/setup` while the bridge runs; the same report from `status --json`, run by the helper, while it is stopped |

Bank and account secrets are not handled here; the programs that use Rapid Bridge keep their own. Testing whether the bank accepts the keys needs those secrets, so that test is done from the program that uses the application.

## The window

The window is one page (`ui/`), embedded in the program and drawn by Microsoft Edge WebView2, which is part of Windows 11 and of most Windows 10 PCs. If it is missing, Setup offers Microsoft's installer. The page loads nothing from the network, and its content policy forbids it to.

- `desk.go` answers the page's calls and runs on any system. `desk_windows.go` hosts the page and does what only Windows can. `page.go` builds the page and checks its messages; each carries a random token made for that window.
- The page never sends an address for Go to open. It names a bank or an application, and Go looks up the rest.
- The window has the signed-in person's own rights. It reads the setup from the running bridge. While the bridge is stopped it shows the last copy it saved in `%LOCALAPPDATA%\RapidBridge`, which holds no secrets or private keys.
- A change that needs administrator rights is marked with a shield. The first one starts a helper, the same program with `--helper`, so Windows asks once. The two talk over a named pipe: the window checks that the program connecting is the helper it started, and the helper checks that the window is the same program. The helper ends with the window (`helper_windows.go`, `ops.go`).

To see the page without Windows, with an invented PC and invented banks:

```
RAPID_PREVIEW=127.0.0.1:8123 go test -run TestPreview -timeout 0 .
```

Then open `http://127.0.0.1:8123/?s=four`. `preview_test.go` lists the other scenes, such as `expired`, `many`, `offline`, `install`, `update` and `uninstall`.

The upload link and the fingerprint of an application's keys come from the bridge's `pkg/keyupload`, which the CLI uses too; [docs/uploading-keys.md](../docs/uploading-keys.md) describes both. `go.mod` points at the bridge module with `replace rapid-bridge => ../`, so build Setup from inside this repository.

## Command line

| Arguments | What it does |
|---|---|
| (none) | Opens the window. |
| `--install MSI [--sha256 SUM] [--prop NAME=value ...] [--log FILE] [--portal P] [--bank B] [--app A]` | The installer's window: the .exe runs the copy of Setup inside it with this (see below). `--prop` takes `PORT`, `PROXY_URL` and `START_WITH_WINDOWS`. Exits with Windows Installer's result, or 1602 when nothing was installed. |
| `--wizard [--portal P] [--bank B] [--app A]` | The first steps alone (see below). The .msi's Finished page opens it. P and B pick the bank, or fill it in when it isn't in the directory; A picks the application. |
| `--settings` | Opens on Settings. Modify in Windows' Installed apps uses it. |
| `--uninstall [--choice all\|keep] [--files APP,...] [--wait PID]` | Asks what to remove, then uninstalls. Uninstall in Windows' Installed apps uses it. With `--choice`, which the window gives its own temporary copy, it starts at once. |
| `--add-bank [--portal P] [--bank B] [--app A]` | Opens on Add your banks. The bank given is listed first and ticked, or filled in when it isn't in the directory. Done or Cancel closes the window, back to the program that opened it. A is accepted, but adding a bank doesn't use it. |
| `--upload APP` | Opens the upload page for the application APP. Done closes the window, back to the program that opened it. Rapid Treasury's Test page uses it. |
| `--renew APP` | Opens Renew keys for the application APP, then the upload page for the new keys. Cancel or Done closes the window, back to the program that opened it. Rapid Treasury's Renew keys uses it. |
| `--start` | Opens the window and starts the bridge. When it can't start, Home says why. |
| `--tray` | The icon near the clock, with no window. Ends at once when this person already has one or has hidden it. |
| `--close-icons`, `--show-icons` | No window. The MSI closes everyone's icon before it changes files, and shows it again afterwards. `--show-icons` works only as SYSTEM. |
| `--helper PIPE` | The window's helper with administrator rights. Only the window starts it. |
| `--first-bank --portal P --bank B --app A` | No window. Adds the bank and the application with one-year keys, writes `FirstBankResult` (`ok` or `error`), `FirstBankMessage`, `FirstBankPortal`, `FirstBankBank` and `FirstBankApp` to `HKLM\SOFTWARE\RapidBridge`, and exits 0 or 1. A silent install with PORTAL, BANK and APP runs it after the bridge starts. |

"Start with Windows" (in Settings, off by default) runs `rapid-bridge installer startup --start-with-windows=true|false`, which changes only the service's start type.

## The icon near the clock

Everyone who signs in gets an icon, from `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`. It is this program with `--tray`, without WebView2 and without administrator rights. Windows puts new icons under "Show hidden icons" until the person drags them out.

| Icon | Meaning |
|---|---|
| Solid blue | Running |
| Outline | Stopped |
| Half filled | Starting or stopping |
| With a yellow triangle | Keys that expire within 30 days or have expired, or the bridge couldn't start |

- A click opens the window, or brings the open one to the front. A right click shows the state, the most urgent thing to do, Open Rapid Bridge, Start or Stop, and Hide this icon.
- Hiding it, there or in Settings ("Icon near the clock"), is remembered for that person (`HideIcon` in `HKCU\Software\RapidBridge\Setup`) and doesn't stop the bridge.
- It sends a notification 30 days, 7 days and 1 day before an application's keys expire, once they have, and when the bridge couldn't start. What was already said is in `told.json` in `%LOCALAPPDATA%\RapidBridge`.
- The bridge counts as failed when its service has ended with an error for 20 seconds, since Windows starts it again after 10.

`tray.go` has the rules, `trayicon.go` draws the icon for the size and taskbar colour in use, and `tray_windows.go` does the rest. `set RAPID_TRAY=1` and then running the compiled tests on Windows shows every state and a notification on the taskbar.

## Installing

`RapidBridge-<version>-x64.exe` runs a copy of Setup with `--install`, as the person signed in. `setup.go` has what the pages do, and `setup_windows.go` what only Windows can.

- **Install** has "Start with Windows" (off) and Connection settings, for the proxy and the port. With an older version installed it is **Update** instead, which keeps the settings. With this version it offers Install again, and with a newer one it installs nothing.
- Windows asks for administrator rights when Install is clicked. The helper copies the MSI to a new folder in `C:\ProgramData` that only administrators can write to, checks that the copy has the SHA-256 the window was started with, asks open Rapid Bridge windows to close, and runs it through `msi.dll` with Windows Installer's own screens off (`msi_windows.go`).
- The helper reports progress over the pipe (`msiprogress.go`), and each answer from the window says whether to go on. Cancel, or a window that is gone, rolls the install back. The window can't be closed meanwhile.
- After a failure, the page shows Windows Installer's error and Open the log. The log is `RapidBridge-install.log` in the administrator's `%TEMP%`, or the `--log` file.

After a new install, one page says that Rapid Bridge is installed and offers to set it up. The first steps follow, numbered at the side. The same helper does them, so Windows doesn't ask again:

1. **Add your banks**, or skip. When a bank can't be reached, the connection settings are offered there too.
2. **Add an application**, or skip. Its keys are made, and its file is downloaded, checked and saved as the person signed in.
3. **Upload the keys**, when there is a bank. "Add another application" goes back a step.
4. **Rapid Bridge is set up**: the applications with their instructions, and Start Rapid Bridge if it is stopped.

## Uninstalling

"Uninstall Rapid Bridge" in Settings, and Uninstall in Windows' Installed apps, open the same page. It asks:

- **Remove everything** (chosen at first) also deletes `C:\ProgramData\RapidBridge` with the banks and private keys, and the person's own settings. **Keep my banks and keys** leaves that folder.
- Files downloaded for the applications are kept. Ticked ones go to the Recycle Bin.

Windows can't delete a program that is running, so the window copies itself to `%TEMP%\RapidBridge-uninstall-<random>` and carries on from there. The banks and keys are deleted only after Windows Installer has succeeded. The copy itself is deleted when Windows next starts. Other people's saved copy of the setup in their own `%LOCALAPPDATA%\RapidBridge` stays; it holds no private keys.

## Applications and banks from the directory

Add application lists the programs in the directory that work with Rapid Bridge, such as Rapid Treasury. Banks offer programs at different times, so the list is read again each time the window opens, and a search for a bank says when that bank doesn't offer a program yet. Download saves the file in the folder shown (Documents unless changed, remembered per user) after checking its size and SHA-256, never replacing an existing file, and then offers Show in folder.

Add your banks lists the banks that use Rapid, and several can be added at once. "My bank isn't listed" asks for the portal address and code. When the directory can't be reached, the window uses the list it saved last.

A bank's page shows the fingerprint of the keys received from it, to compare with the one the bank gives. [docs/uploading-keys.md](../docs/uploading-keys.md) has the format.

Both lists come from the Rapid directory, a read-only JSON API (`pkg/directory` has the protocol):

```
GET {DIRECTORY_URL}/api/v1/rapid-clients        GET {DIRECTORY_URL}/api/v1/rapid-clients/{id}
GET {DIRECTORY_URL}/api/v1/banks                GET {DIRECTORY_URL}/api/v1/banks/{code}
```

Build Setup with `DIRECTORY_URL=https://... ./build.sh <version>`; without it, banks and applications are typed in. The lists and the files are fetched through the bridge's proxy when it has one. Rapid Links will serve the directory later.

### Installers

An application with `kind: installer` has Install on its page instead of Download, and its installer opens after Add application has made its keys. Setup (`clientinstall.go`):

1. Downloads it to `%LOCALAPPDATA%\RapidBridge\installers` and checks its size and SHA-256.
2. Checks its signature. Windows has to trust it, and the certificate's organisation has to be `installerSigner` ("Rara Labs").
3. Has the helper copy it to a new folder in ProgramData that only administrators can write to, check that copy's SHA-256 and signature again, and run it with administrator rights.
4. Waits for it. Exit code 0 is done, 3010 done with a restart needed, 1602 cancelled; any other is a failure. Then both copies are deleted.

Until Rara Labs has a certificate, it also runs an `.exe` with no signature at all, once the person has been warned and clicks "Run it anyway" (`allowUnsignedInstallers`). Until then the directory's SHA-256 is all that vouches for the file, so whoever can change the directory can change what runs with administrator rights. A broken signature, another signer and a wrong SHA-256 are still refused. When the certificate is here: set `installerSigner` to the organisation exactly as the certificate has it, and `allowUnsignedInstallers` to `false`.

## Build

```
./build.sh 1.2.0        # writes ../installer/out/RapidBridgeSetup.exe
DIRECTORY_URL=https://catalog.example.com ./build.sh 1.2.0   # with Rapid clients and banks
```

`build.sh` needs only Go: it cross-compiles for Windows and adds the icon and a manifest (no administrator rights, common controls 6, DPI aware) with go-winres.
