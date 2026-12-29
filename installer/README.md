# Windows installer

One file ships: `RapidBridge-<version>-x64.exe`. It installs the bridge on one PC for programs on that PC, such as accounting or ERP software.

**Needs** 64-bit Windows 10 version 1803 or later, Windows 11, or Windows Server 2019 or later. The MSI refuses older versions.

**Every user of the PC can use the bridge**, with the applications set up in it. Don't install it on a PC where that isn't acceptable.

What it installs:

- `C:\Program Files\Rapid Bridge\rapid-bridge.exe` and `RapidBridgeSetup.exe` ("Rapid Bridge" in the Start menu, called Setup in these pages)
- Windows service `RapidBridge`, running as its own virtual account `NT SERVICE\RapidBridge` rather than LocalSystem. It restarts 10 seconds after a crash. By default it does not start with Windows, and the install stops it again once it has checked it: it runs when a program or a person starts it. "Start Rapid Bridge when Windows starts" in the installer, "Start with Windows" in Rapid Bridge's Settings, or `START_WITH_WINDOWS=1`, changes that.
- Signed-in users (`INTERACTIVE`) may start and stop the service, without administrator rights, so a program on the PC can start the bridge when it needs it. They can't change or remove the service.
- `C:\ProgramData\RapidBridge`: `.env`, `_rapid_bridge_data`, `certs`, `logs`. SYSTEM and Administrators have full control; the service account can read it and write only `logs`.
- `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, value `RapidBridge`: the icon near the clock, for everyone who signs in. It shows the bridge's state and doesn't start or stop anything by itself.
- The bridge serves `https://127.0.0.1:<PORT>` (default 18443) behind an access key, with a certificate made for this PC and added to the machine's trusted roots.
- `HKLM\SOFTWARE\RapidBridge`: `Port`, `Address`, `AccessKey`, `CertThumbprint`, `Home`, `Proxy` (without its password), `StartWithWindows` (`1` or empty). Every local user can read it, which is why every user and program on the PC can call the bridge.

The .exe holds the MSI (`RapidBridge-<version>-x64.msi`) and a copy of Rapid Bridge Setup. The code is in `launcher/`. The person sees one window, Setup's, from the first page to the last:

1. The .exe writes the MSI and Setup to a new temporary folder and runs Setup's installer window from it (`--install <msi> --sha256 <sum>`), all as the person signed in.
2. Windows asks for administrator rights once, when Install is clicked. Setup's helper gets them, checks the MSI again and installs it (see "Installing" in `setup-app/README.md`).
3. After a new install the window goes on to the banks, an application and its keys. It saves downloads itself, as the person signed in, even when the administrator is someone else: IT typing their password at Windows' prompt.
4. Once the window closes, the .exe removes the files it wrote and exits with Windows Installer's exit code.

`/quiet` runs msiexec directly, with no window.

The MSI runs `rapid-bridge installer configure | verify | remove` (hidden commands, see `cmd/cli/installer_windows.go` and `internal/installer`). The bridge creates the access key and the certificate itself, so neither passes through the MSI or its logs. The proxy is hidden from the logs as well, and reaches the bridge on stdin (`--proxy-stdin`), not on a command line other users could see. Rapid Bridge Setup does the same when it changes the proxy.

| Action | Result |
|---|---|
| Install | Writes the settings, then starts the service, checks it answers over HTTPS with the trusted certificate, and stops it again unless it starts with Windows. If any step fails, everything is undone. |
| Change (Installed apps → Rapid Bridge → Modify) | Opens Rapid Bridge's Settings: port, proxy and start with Windows. |
| Upgrade (a newer .exe) | Keeps the port, proxy, start with Windows, access key and certificate. A bridge that was running is running afterwards; a stopped one stays stopped. If any step fails or the person cancels, the old version is put back with its settings, and started again if it was running. |
| Install again (the same version's .exe, "Install again") | Puts every file and setting back, like an upgrade to the same version. Another build with the same version number replaces the installed one. `/quiet` does nothing when that exact package is already installed. |
| Uninstall (Installed apps → Rapid Bridge → Uninstall, or Settings) | Opens Rapid Bridge, which asks whether to delete `C:\ProgramData\RapidBridge` with the banks and keys (chosen at first) or keep it. Either way the program, the service, the certificate trust and the registry settings go. |
| Silent uninstall (`msiexec /x {ProductCode} /qn`) | The same, and keeps `C:\ProgramData\RapidBridge`: its keys are registered at the bank, so reinstalling picks them up. |

Installed apps shows one entry, `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\RapidBridge`, which the MSI writes with the commands above. Windows Installer's own entry, under the product code, is hidden (`SystemComponent`). Inventory tools that list hidden entries see both. `QuietUninstallString` has the silent command with the current product code.

### The icon near the clock

It runs from the installed `RapidBridgeSetup.exe`, so the MSI closes it before Windows Installer looks for files in use (`RB_CloseIcons`), for everyone signed in when an administrator installs. It is shown again, for everyone signed in, after an install or upgrade (`RB_ShowIcons`) and after a rollback (`RB_IconsBack`). Silent installs do the same. A failure in any of these is ignored: the icon comes back at the next sign-in.

### How an upgrade is undone

The old version is removed inside Windows Installer's transaction (`MajorUpgrade Schedule="afterInstallExecute"`), so a rollback brings back its files and service. The rest is in `CustomActions.cs`, because Windows Installer doesn't know about it:

1. `RecordState` notes whether the service is running, before anything stops it.
2. `UpgradeBackup` copies `.env`, the certificate, `HKLM\SOFTWARE\RapidBridge`, and the service's start type and permissions to `C:\ProgramData\RapidBridge\upgrade-backup`. If that fails, the upgrade stops there.
3. `UpgradeRestore` runs only in a rollback, and puts them back. It runs twice: for the settings alone before Windows Installer starts a service it had stopped, and for everything at the end.
4. `UpgradeCleanup` deletes the copy after a success.

Banks and keys (`_rapid_bridge_data`) are not touched by an upgrade, so they aren't copied. A version that changes their format has to keep them readable by the version before it.

## Silent install

```
RapidBridge-1.2.0-x64.exe /quiet [NAME=value ...] [/log FILE]
RapidBridge-1.2.0-x64.exe /extract FOLDER
```

- `/quiet` installs with no screens (msiexec `/qn`). `/log FILE` writes Windows Installer's verbose log, with or without `/quiet`.
- `NAME` is one of `PORT`, `PROXY_URL`, `START_WITH_WINDOWS`, `PORTAL`, `BANK`, `APP`.
- `/extract FOLDER` writes `RapidBridge-<version>-x64.msi` into FOLDER and installs nothing. Group Policy software installation needs the .msi; the same properties work with `msiexec /i ... /qn`.
- Any other argument is refused with exit code 87 and the usage text.
- The exit code is msiexec's: 0, or 3010 when Windows needs a restart, or 1603 when the install failed.

The .exe is a Windows program, not a console one, so `cmd` doesn't wait for it. Wait for it with `start /wait` or PowerShell's `Start-Process -Wait`:

```
start /wait RapidBridge-1.2.0-x64.exe /quiet PORT=18443 PROXY_URL=http://proxy.example.com:8080 /log C:\Windows\Temp\rapid-bridge.log
start /wait RapidBridge-1.2.0-x64.exe /quiet PORTAL=portal.bankabc.rapidlinks.io BANK=abcbank APP=erp-abc
```

Without `PORT`, `PROXY_URL` and `START_WITH_WINDOWS`, an upgrade keeps the current values. `START_WITH_WINDOWS=1` starts the service with Windows; `START_WITH_WINDOWS=0` turns that off. The proxy must be `http://`, `https://` or `socks5://`.

`PORTAL`, `BANK` and `APP` add the first bank and application, with one-year keys, on a new silent install (not on upgrades, and not in the window: there they pick the bank and the application). In the window, `PORT`, `PROXY_URL` and `START_WITH_WINDOWS` fill in its settings. The result is in `HKLM\SOFTWARE\RapidBridge`: `FirstBankResult` is `ok` or `error`, and `FirstBankMessage` says why it failed. The bank then needs the application's keys: open Rapid Bridge.

## Screens

From the .exe, everything is in Setup's window; `setup-app/README.md` describes it.

The MSI's own screens (`UI.wxs`) show only when someone opens the .msi itself: Welcome → Ready → progress → Finished, with the same Advanced window. On a new install Finished has "Set up programs and a bank now", ticked, and Finish opens `RapidBridgeSetup.exe --wizard`, the first steps alone. Install shows the administrator shield only when these screens run without administrator rights. The custom actions are in `CustomActions/CustomActions.cs`.

## Building

1. Build the bridge for Windows on any machine:

   ```
   GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o installer/out/rapid-bridge.exe ./cmd/main.go
   ```

2. Build Rapid Bridge Setup with `setup-app/build.sh`, which writes `out/RapidBridgeSetup.exe`.

3. On Windows, with the .NET 8 SDK, WiX 5 (`dotnet tool install --global wix --version 5.0.2`) and Go:

   ```
   .\installer\build.ps1 -Version 1.2.0
   ```

   It builds `out\RapidBridge-1.2.0-x64.msi`, then `out\release\RapidBridge-1.2.0-x64.exe` around it, with the MSI and `RapidBridgeSetup.exe` inside. `-MsiOnly` stops after the MSI. The launcher embeds them only when built with `-tags withmsi`, which `build.ps1` passes; without the tag it still builds, from a fresh clone, but has neither inside.

Neither file is code-signed yet, so Windows shows "Unknown publisher" in the UAC prompt.
