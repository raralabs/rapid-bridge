# Rapid Bridge Setup

The Windows program that adds banks and applications to the Rapid Bridge installed on the same PC, and makes the application keys to upload to each bank's portal. The MSI installs it next to `rapid-bridge.exe` and adds it to the Start menu. It asks for administrator rights when it opens, because the keys are in `C:\ProgramData\RapidBridge`, which only administrators can open.

It doesn't do any cryptography itself. It runs the bridge's own commands and reads the bridge's report:

| Action | Bridge command |
|---|---|
| Add a bank | `init bank --slug <code> --rapidUrl https://<portal>/api/v1 --rapidAPIUrl https://<portal>/connect --fetch --overwrite --json` |
| Add an application | `init app --slug <slug> --generate --valid-days <n> --json` |
| Renew keys | `init app --slug <slug> --generate --new-keys --valid-days <n> --json` |
| Main window | `status --json`, the same report as `GET /api/v1/setup`, read from the data folder, so the service need not run |

Bank and account secrets are not handled here; the programs that use Rapid Bridge keep their own. Testing whether the bank accepts the keys needs those secrets, so that test is done from the program that uses the application.

It is a native Windows program built with [walk](https://github.com/tailscale/walk): Win32 controls, no cgo, no WebView. The window copies the installer's dialogs: white banner, grey body, buttons along the bottom with Advanced… on the left. Add a bank, Add an application, Renew and Upload keys are wizard pages in the same window. Banks and applications are separate: an application's keys can be uploaded to any bank added here. The main window lists the banks, then the applications. Add a bank is one page, then a page saying the bank is added, with a shortcut to Add an application. Add an application asks for the slug, then opens Upload keys. Upload keys asks for the bank (the one chosen last time, or the only one) and shows that bank's link; the user repeats it for each bank. The logic is in `app.go` and `core.go` and runs on any system; the window is `ui_windows.go`.

The window doesn't use walk's layouts. `pages.go` describes each page and dialog, and `layout.go` works out every control's rectangle in pixels for the monitor's DPI, measuring text with the fonts the window uses. The window opens at 620x460 at 100% (930x690 at 150%, 1240x920 at 200%), like the MSI dialogs, centred on the work area and never larger than it. It can be resized down to 580x460; the list takes the extra space.

The upload link and the fingerprint on the Upload keys page come from the bridge's `pkg/keyupload`, which the CLI uses too; the bridge's README describes both under "Uploading keys". `go.mod` points at the bridge module with `replace rapid-bridge => ../`, so build Setup from inside this repository.

## Command line

| Arguments | What it does |
|---|---|
| (none) | Opens the main window. |
| `--install MSI [--prop NAME=value ...] [--log FILE] [--handoff N --documents D] [--portal P] [--bank B] [--app A]` | The installer's window: the .exe runs the copy of Setup inside it with this (see below). `--prop` takes `PORT`, `PROXY_URL` and `START_WITH_WINDOWS`. Exits with Windows Installer's result. |
| `--wizard [--portal P] [--bank B] [--app A] [--handoff N --documents D]` | The first-run wizard (see below). The .msi's Finished page opens it. P and B fill in Add a bank; A is ticked if it is a listed program's client ID, and is otherwise filled in for Another program. With `--handoff`, the downloads wait for the installer, which saves them as the person signed in; D is that person's Documents folder. Without it, Setup saves them itself. |
| `--add-bank [--portal P] [--bank B] [--app A]` | Opens on Add a bank, filled in with any values given. A given A is filled in on Add an application afterwards, and its Upload keys page starts on that bank. |
| `--upload APP` | Opens Upload keys for the application APP. Finish closes Setup, back to the program that opened it. Rapid Treasury's Test page uses it. |
| `--renew APP` | Opens Renew keys for the application APP, then Upload keys for the new keys. Cancel on Renew keys, or Finish on Upload keys, closes Setup, back to the program that opened it. Rapid Treasury's Renew keys uses it. |
| `--first-bank --portal P --bank B --app A` | No window. Adds the bank and the application with one-year keys, writes `FirstBankResult` (`ok` or `error`), `FirstBankMessage`, `FirstBankPortal`, `FirstBankBank` and `FirstBankApp` to `HKLM\SOFTWARE\RapidBridge`, and exits 0 or 1. A silent install with PORTAL, BANK and APP runs it after the bridge starts. |

"Show key versions in the list" (in Advanced) is saved per user in `HKCU\Software\RapidBridge\Setup`. "Start Rapid Bridge when Windows starts" (in Advanced, off by default) runs `rapid-bridge installer startup --start-with-windows=true|false`, which changes only the service's start type.

## The installer's window

`RapidBridge-<version>-x64.exe` runs a copy of Setup with `--install`, so installing and setting up happen in one window:

- **Install Rapid Bridge** (or **Update Rapid Bridge** from an older version): "Start Rapid Bridge when Windows starts" (off) and Advanced… for the proxy and the port. When this version or a newer one is installed, the page says so: Open Rapid Bridge Setup goes to the main page.
- **Installing**: Setup runs the MSI through `msi.dll` with Windows Installer's own screens off (`msi_windows.go`) and shows its progress (`msiprogress.go`). Cancel rolls it back. The window can't be closed meanwhile. The verbose log goes to `RapidBridge-<version>-install.log` in `%TEMP%`, or to `--log`.
- After a new install, the wizard below. After an update, a page saying so. After a failure, Windows Installer's error and Open the log.

## The first-run wizard

After a new install, in the installer's window, or from the .msi's Finished page with `--wizard`:

1. **What will use Rapid Bridge?** First "Another program: I'll enter its application details myself", since any program the bank supports works. Then the Rapid clients from the directory, in a section per publisher: "From Rara Labs" says Rara Labs makes Rapid Bridge and that these are its own, optional programs. Each shows its name and version, its description (or summary), a line with its requirements, size and release date, and More about it when the directory gives a page (opened in the browser through Explorer, so not as an administrator). Nothing is ticked unless the installer's `APP` names a program, and Next with nothing ticked goes on to the bank. A kind Setup can't set up yet (an installer) is listed without a box. Without the directory, only Another program is offered. Once a program is ticked, "Save downloads in" shows under the last ticked one, with the folder (Documents unless changed) and Change….
2. **Add a bank**, as from the main window, with Skip.
3. **Keys.** Each listed program's client ID is its application slug, so its keys are made with nothing to type (or its existing keys are used). Another program opens Add an application for its slug.
4. **Upload keys**, once per program, with Next > instead of Finish. Skipped when there is no bank.
5. **Rapid Bridge is set up**: the bank, each program and its directory instructions. Setup downloads each program and checks its size and SHA-256, and shows "Open … when I click Finish" (ticked). With `--handoff` the files wait in a new folder `C:\ProgramData\RapidBridge-download-<random>`, which only administrators can write to. When the window closes, Setup lists them, with the folder to save in and the boxes ticked, in `SetupHandoff` in `HKLM\SOFTWARE\RapidBridge` (`pkg/handoff`). The installer then saves them and opens the ticked ones as the person signed in. Without `--handoff`, Setup saves them in the chosen folder, offers Show in folder, and opens the ticked ones through Explorer, so they run with the desktop's normal rights.

Cancel on any page closes Setup; nothing is handed to the installer then.

## Rapid clients and banks

Rapid clients… on the main window lists the programs in the directory that work with Rapid Bridge, such as Rapid Treasury, in the same sections and with the same details as the wizard. Download saves one in the folder under "Save downloads in" (Documents until Change… picks another, remembered per user) after checking its size and SHA-256, never replacing an existing file, and then offers Show in folder. Setup doesn't open the file itself: it runs as an administrator, and so would the file.

Add a bank shows Your bank, a drop-down of the banks that use Rapid. Choosing one fills in the portal address and bank code, and Add a bank uses the bank's own API addresses (Advanced still overrides them). The last choice, Another bank, is for one that isn't listed. If the list doesn't load, the page asks for the address and code as before.

Both lists come from the Rapid directory, a read-only JSON API (`pkg/directory` has the protocol):

```
GET {DIRECTORY_URL}/api/v1/rapid-clients        GET {DIRECTORY_URL}/api/v1/rapid-clients/{id}
GET {DIRECTORY_URL}/api/v1/banks                GET {DIRECTORY_URL}/api/v1/banks/{code}
```

Build Setup with `DIRECTORY_URL=https://... ./build.sh <version>`; without it, Setup has no Rapid clients… button and no Your bank. The lists and the files are fetched through the bridge's proxy when it has one. Rapid Links will serve the directory later.

## Build

```
./build.sh 1.2.0        # writes ../installer/out/RapidBridgeSetup.exe
DIRECTORY_URL=https://catalog.example.com ./build.sh 1.2.0   # with Rapid clients and banks
```

`build.sh` needs only Go: it cross-compiles for Windows and adds the icon and a manifest (administrator rights, common controls 6, DPI aware) with go-winres.
