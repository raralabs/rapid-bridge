using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Security.Cryptography.X509Certificates;
using System.Security.Principal;
using System.ServiceProcess;
using System.Text;
using System.Threading;
using Microsoft.Win32;
using WixToolset.Dtf.WindowsInstaller;

namespace RapidBridge.Installer
{
    public class CustomActions
    {
        // ===== Advanced: port and proxy =====

        // Runs when the installer starts: splits the remembered proxy
        // address into the Advanced window's fields. The saved address has
        // no password (the bridge keeps it), so the password field starts
        // empty and an empty password keeps the saved one.
        [CustomAction]
        public static ActionResult SplitProxy(Session session)
        {
            string proxy = (session["PROXY_URL"] ?? "").Trim();
            session["PROXY_HOST"] = "";
            session["PROXY_PORT"] = "";
            session["PROXY_USER"] = "";
            session["PROXY_AUTH"] = "";
            session["PROXY_SHOW"] = "";
            if (proxy.Length == 0)
            {
                return ActionResult.Success;
            }
            Uri uri;
            if (!Uri.TryCreate(proxy.IndexOf("://", StringComparison.Ordinal) < 0 ? "http://" + proxy : proxy, UriKind.Absolute, out uri))
            {
                return ActionResult.Success;
            }
            session["PROXY_HOST"] = uri.Scheme == "http" ? uri.Host : uri.Scheme + "://" + uri.Host;
            session["PROXY_PORT"] = uri.Port.ToString(CultureInfo.InvariantCulture);
            string user = UserOf(uri);
            if (user.Length > 0)
            {
                session["PROXY_USER"] = user;
                session["PROXY_AUTH"] = "1";
            }
            session["PROXY_SHOW"] = uri.Host + ":" + uri.Port.ToString(CultureInfo.InvariantCulture);
            return ActionResult.Success;
        }

        // OK in the Advanced window: builds PROXY_URL from the fields, then
        // checks the port and the proxy like CheckSettings.
        [CustomAction]
        public static ActionResult CheckAdvanced(Session session)
        {
            string proxyCheck = "ok";
            if (session["PROXY_MODE"] == "proxy")
            {
                string url = ComposeProxy(session);
                if (url == null)
                {
                    proxyCheck = "invalid";
                }
                else
                {
                    session["PROXY_URL"] = url;
                    Uri uri = new Uri(url);
                    session["PROXY_SHOW"] = uri.Host + ":" + uri.Port.ToString(CultureInfo.InvariantCulture);
                }
            }
            return Check(session, proxyCheck);
        }

        // Install on the Ready page: the default port may be taken on this
        // PC even if nobody opened Advanced. Sets:
        //   PORT_CHECK     ok | invalid | inuse
        //   PROXY_CHECK    ok | invalid
        //   RB_SETTINGS_OK 1 when both are ok
        [CustomAction]
        public static ActionResult CheckSettings(Session session)
        {
            string proxyCheck = "ok";
            if (session["PROXY_MODE"] == "proxy" && !ProxyValid((session["PROXY_URL"] ?? "").Trim()))
            {
                proxyCheck = "invalid";
            }
            return Check(session, proxyCheck);
        }

        static ActionResult Check(Session session, string proxyCheck)
        {
            string portText = (session["PORT"] ?? "").Trim();
            string savedPort = (session["SAVED_PORT"] ?? "").Trim();
            string portCheck = "ok";
            int port;
            if (!int.TryParse(portText, NumberStyles.None, CultureInfo.InvariantCulture, out port) || port < 1024 || port > 65535)
            {
                portCheck = "invalid";
            }
            else
            {
                session["PORT"] = port.ToString(CultureInfo.InvariantCulture);
                // The installed bridge holds its own port; keeping it is fine.
                if (port.ToString(CultureInfo.InvariantCulture) != savedPort && !PortFree(port))
                {
                    portCheck = "inuse";
                }
            }
            session["PORT_CHECK"] = portCheck;
            session["PROXY_CHECK"] = proxyCheck;
            session["RB_SETTINGS_OK"] = portCheck == "ok" && proxyCheck == "ok" ? "1" : "";
            // The proxy address may hold a password, so it is not logged.
            session.Log("Check: port " + portText + " " + portCheck + ", proxy " + proxyCheck);
            return ActionResult.Success;
        }

        // The same rules as proxyURL in setup-app/core.go. Returns null when
        // the fields don't make an address.
        static string ComposeProxy(Session session)
        {
            string host = (session["PROXY_HOST"] ?? "").Trim();
            string port = (session["PROXY_PORT"] ?? "").Trim();
            bool auth = session["PROXY_AUTH"] == "1";
            string user = auth ? (session["PROXY_USER"] ?? "").Trim() : "";
            string password = auth ? (session["PROXY_PASSWORD"] ?? "") : "";
            string scheme = "http";
            int sep = host.IndexOf("://", StringComparison.Ordinal);
            if (sep >= 0)
            {
                scheme = host.Substring(0, sep).ToLowerInvariant();
                host = host.Substring(sep + 3).TrimEnd('/');
            }
            if ((scheme != "http" && scheme != "https" && scheme != "socks5") || host.Length == 0 ||
                host.IndexOfAny(new[] { ' ', '\t', '"', '\'', '\\', '@', '/' }) >= 0)
            {
                return null;
            }
            // "proxy.corp.local:8080" in the address box, port box empty.
            int colon = host.LastIndexOf(':');
            if (port.Length == 0 && colon > 0 && host.IndexOf(']') < colon)
            {
                port = host.Substring(colon + 1);
                host = host.Substring(0, colon);
            }
            int n;
            if (!int.TryParse(port, NumberStyles.None, CultureInfo.InvariantCulture, out n) || n < 1 || n > 65535 || host.Length == 0)
            {
                return null;
            }
            if (password.Length > 0 && user.Length == 0)
            {
                return null;
            }
            string userInfo = "";
            if (user.Length > 0)
            {
                userInfo = Uri.EscapeDataString(user);
                if (password.Length > 0)
                {
                    userInfo += ":" + Uri.EscapeDataString(password);
                }
                else
                {
                    // An address typed on the command line may carry the
                    // password; keep it when only the port changed.
                    string old = OldPassword((session["PROXY_URL"] ?? "").Trim(), scheme, host, n, user);
                    if (old != null)
                    {
                        userInfo += ":" + old;
                    }
                }
                userInfo += "@";
            }
            string url = scheme + "://" + userInfo + host + ":" + n.ToString(CultureInfo.InvariantCulture);
            return ProxyValid(url) ? url : null;
        }

        static string OldPassword(string oldUrl, string scheme, string host, int port, string user)
        {
            Uri old;
            if (oldUrl.Length == 0 || !Uri.TryCreate(oldUrl, UriKind.Absolute, out old) || old.Scheme != scheme ||
                !string.Equals(old.Host, host, StringComparison.OrdinalIgnoreCase) || UserOf(old) != user)
            {
                return null;
            }
            int i = old.UserInfo.IndexOf(':');
            return i < 0 ? null : old.UserInfo.Substring(i + 1);
        }

        static string UserOf(Uri uri)
        {
            string info = uri.UserInfo;
            int i = info.IndexOf(':');
            return Uri.UnescapeDataString(i < 0 ? info : info.Substring(0, i));
        }

        static bool PortFree(int port)
        {
            foreach (IPEndPoint ep in IPGlobalProperties.GetIPGlobalProperties().GetActiveTcpListeners())
            {
                if (ep.Port == port)
                {
                    return false;
                }
            }
            // Also catches ports Windows has reserved (e.g. for Hyper-V).
            TcpListener listener = new TcpListener(IPAddress.Loopback, port);
            try
            {
                listener.ExclusiveAddressUse = true;
                listener.Start();
                return true;
            }
            catch (SocketException)
            {
                return false;
            }
            finally
            {
                try { listener.Stop(); } catch (SocketException) { }
            }
        }

        // Mirrors the bridge's own check (resolveProxy in
        // internal/installer/machine.go); the bridge checks again when it
        // writes the settings.
        static bool ProxyValid(string proxy)
        {
            if (proxy.Length == 0 || proxy.IndexOfAny(new[] { ' ', '\t', '"', '\'', '\\' }) >= 0)
            {
                return false;
            }
            if (proxy.IndexOf("://", StringComparison.Ordinal) < 0)
            {
                proxy = "http://" + proxy;
            }
            Uri uri;
            if (!Uri.TryCreate(proxy, UriKind.Absolute, out uri) || uri.Host.Length == 0)
            {
                return false;
            }
            return uri.Scheme == "http" || uri.Scheme == "https" || uri.Scheme == "socks5";
        }

        // ===== After installing =====

        // Finish with "Set up programs and a bank now" ticked: opens Rapid
        // Bridge's first steps, with the bank picked when PORTAL or BANK
        // were given and APP chosen. Only when someone opens the .msi
        // itself: the .exe installs it from Setup's window.
        //
        // This runs from the installer's screens, as the user who started
        // them. The window asks for administrator rights when it needs them.
        [CustomAction]
        public static ActionResult LaunchSetup(Session session)
        {
            try
            {
                bool elevated = new WindowsPrincipal(WindowsIdentity.GetCurrent()).IsInRole(WindowsBuiltInRole.Administrator);
                session.Log("LaunchSetup: elevated=" + elevated);
                string exe = session.Format("[#SetupExe]");
                StringBuilder args = new StringBuilder("--wizard");
                foreach (string[] kv in new[] { new[] { "--portal", "PORTAL" }, new[] { "--bank", "BANK" }, new[] { "--app", "APP" } })
                {
                    string v = (session[kv[1]] ?? "").Trim();
                    if (v.Length > 0)
                    {
                        args.Append(' ').Append(kv[0]).Append(' ').Append(Quote(v));
                    }
                }
                ProcessStartInfo psi = new ProcessStartInfo(exe, args.ToString());
                psi.UseShellExecute = true;
                Process.Start(psi);
            }
            catch (Exception e)
            {
                session.Log("LaunchSetup: " + e.Message);
            }
            return ActionResult.Success;
        }

        // ===== Configure (deferred, as SYSTEM) =====

        // Runs "rapid-bridge.exe installer configure" and sends the proxy on
        // stdin, so its password never appears on a command line where
        // other users could see it. CustomActionData is
        // port|exe|home|start|proxy, with the proxy last because it may
        // contain "|". start is "1" to start the service with Windows. The
        // proxy is never logged.
        [CustomAction]
        public static ActionResult Configure(Session session)
        {
            string[] d = (session["CustomActionData"] ?? "").Split(new[] { '|' }, 5);
            if (d.Length < 4)
            {
                session.Log("Configure: CustomActionData is incomplete");
                return ActionResult.Failure;
            }
            string start = d[3] == "1" ? "true" : "false";
            string proxy = d.Length == 5 ? d[4] : "";
            ProcessStartInfo psi = new ProcessStartInfo(d[1],
                "--home " + Quote(d[2].TrimEnd('\\')) + " installer configure --port " + Quote(d[0]) +
                " --start-with-windows=" + start + " --proxy-stdin");
            psi.UseShellExecute = false;
            psi.CreateNoWindow = true;
            psi.RedirectStandardInput = true;
            psi.RedirectStandardOutput = true;
            psi.RedirectStandardError = true;
            try
            {
                using (Process p = Process.Start(psi))
                {
                    p.StandardInput.WriteLine(proxy);
                    p.StandardInput.Close();
                    var stderr = p.StandardError.ReadToEndAsync();
                    string stdout = p.StandardOutput.ReadToEnd();
                    p.WaitForExit();
                    session.Log("Configure: " + stdout + stderr.Result);
                    if (p.ExitCode != 0)
                    {
                        session.Log("Configure: rapid-bridge.exe exited with " + p.ExitCode.ToString(CultureInfo.InvariantCulture));
                        return ActionResult.Failure;
                    }
                }
            }
            catch (Exception e)
            {
                session.Log("Configure: " + e.Message);
                return ActionResult.Failure;
            }
            return ActionResult.Success;
        }

        // ===== Upgrade: keep the old version's settings and state =====

        const string ServiceName = "RapidBridge";
        const string SettingsKey = @"SOFTWARE\RapidBridge";
        // What "installer configure" writes in the data folder. The banks
        // and keys are not touched by an upgrade.
        static readonly string[] SettingsFiles = { ".env", @"certs\bridge.crt", @"certs\bridge.key" };

        static string BackupFolder(string home) { return Path.Combine(home, "upgrade-backup"); }

        // Immediate, before anything stops the service. Sets RB_WAS_RUNNING
        // and the flag that makes "installer verify" leave it running.
        [CustomAction]
        public static ActionResult RecordState(Session session)
        {
            bool running = false;
            try
            {
                using (ServiceController s = new ServiceController(ServiceName))
                {
                    running = s.Status == ServiceControllerStatus.Running || s.Status == ServiceControllerStatus.StartPending;
                }
            }
            catch (InvalidOperationException) { } // no such service: a new install
            session["RB_WAS_RUNNING"] = running ? "1" : "";
            session["RB_VERIFY_FLAGS"] = running ? " --keep-running" : "";
            session.Log("RecordState: running=" + running);
            return ActionResult.Success;
        }

        // Deferred, as SYSTEM. The copy is in the data folder, so only
        // administrators and the service can read it, like the originals.
        [CustomAction]
        public static ActionResult UpgradeBackup(Session session)
        {
            string home = session["CustomActionData"].Split('|')[0];
            string backup = BackupFolder(home);
            try
            {
                if (!Directory.Exists(home))
                {
                    session.Log("UpgradeBackup: no data folder");
                    return ActionResult.Success;
                }
                if (Directory.Exists(backup))
                {
                    Directory.Delete(backup, true);
                }
                Directory.CreateDirectory(backup);
                foreach (string name in SettingsFiles)
                {
                    string from = Path.Combine(home, name);
                    if (File.Exists(from))
                    {
                        string to = Path.Combine(backup, name);
                        Directory.CreateDirectory(Path.GetDirectoryName(to));
                        File.Copy(from, to);
                    }
                }
                string output;
                using (RegistryKey key = LocalMachine().OpenSubKey(SettingsKey))
                {
                    if (key != null && Run(session, "reg.exe", @"export HKLM\" + SettingsKey + " " + Quote(Path.Combine(backup, "settings.reg")) + " /y /reg:64", out output) != 0)
                    {
                        throw new IOException("the registry settings could not be saved: " + output);
                    }
                }
                using (RegistryKey key = LocalMachine().OpenSubKey(@"SYSTEM\CurrentControlSet\Services\" + ServiceName))
                {
                    if (key != null)
                    {
                        if (Run(session, "sc.exe", "sdshow " + ServiceName, out output) != 0)
                        {
                            throw new IOException("the service's permissions could not be read: " + output);
                        }
                        File.WriteAllLines(Path.Combine(backup, "service.txt"), new[]
                        {
                            Convert.ToString(key.GetValue("Start"), CultureInfo.InvariantCulture),
                            output.Trim(),
                        });
                    }
                }
                session.Log("UpgradeBackup: saved");
                return ActionResult.Success;
            }
            catch (Exception e)
            {
                session.Log("UpgradeBackup: " + e);
                return ActionResult.Failure; // nothing has changed yet
            }
        }

        // Rollback, as SYSTEM. It runs twice. First, as "settings", right
        // after a failed "configure", before Windows Installer starts a
        // service it had stopped: with the new settings, such as a port in
        // use, that start would be retried for minutes. Last, for
        // everything, once Windows Installer has put the old files,
        // registry and service back. Each step is tried even if another
        // fails.
        [CustomAction]
        public static ActionResult UpgradeRestore(Session session)
        {
            string[] d = session["CustomActionData"].Split('|');
            bool settingsOnly = d.Length > 2 && d[2] == "settings";
            string home = d[0];
            bool wasRunning = d.Length > 1 && d[1] == "1";
            string backup = BackupFolder(home);
            if (!Directory.Exists(backup))
            {
                session.Log("UpgradeRestore: nothing was saved");
                return ActionResult.Success;
            }
            bool ok = true;
            Action<string, Action> step = (what, action) =>
            {
                try
                {
                    action();
                    session.Log("UpgradeRestore: " + what);
                }
                catch (Exception e)
                {
                    ok = false;
                    session.Log("UpgradeRestore: " + what + " failed: " + e.Message);
                }
            };
            step("certificate", () => RestoreTrust(Path.Combine(home, SettingsFiles[1]), Path.Combine(backup, SettingsFiles[1])));
            step("settings files", () =>
            {
                foreach (string name in SettingsFiles)
                {
                    string from = Path.Combine(backup, name);
                    if (File.Exists(from))
                    {
                        File.Copy(from, Path.Combine(home, name), true);
                    }
                }
            });
            step("registry settings", () =>
            {
                string file = Path.Combine(backup, "settings.reg");
                if (File.Exists(file))
                {
                    Need(session, "reg.exe", "import " + Quote(file) + " /reg:64");
                }
            });
            if (settingsOnly)
            {
                return ActionResult.Success;
            }
            step("service", () =>
            {
                string file = Path.Combine(backup, "service.txt");
                if (!File.Exists(file))
                {
                    return;
                }
                string[] saved = File.ReadAllLines(file);
                // Windows Installer puts the service back as its package
                // describes it: without these.
                Need(session, "sc.exe", "config " + ServiceName + " start= " + (saved[0] == "2" ? "auto" : "demand"));
                Need(session, "sc.exe", "failure " + ServiceName + " reset= 86400 actions= restart/10000/restart/10000/restart/10000");
                Need(session, "sc.exe", "sdset " + ServiceName + " " + saved[1]);
            });
            step(wasRunning ? "started again" : "left stopped", () =>
            {
                using (ServiceController s = new ServiceController(ServiceName))
                {
                    if (wasRunning && s.Status != ServiceControllerStatus.Running)
                    {
                        if (s.Status != ServiceControllerStatus.StartPending)
                        {
                            s.Start();
                        }
                        s.WaitForStatus(ServiceControllerStatus.Running, TimeSpan.FromSeconds(30));
                    }
                    else if (!wasRunning && s.Status != ServiceControllerStatus.Stopped)
                    {
                        s.Stop();
                        s.WaitForStatus(ServiceControllerStatus.Stopped, TimeSpan.FromSeconds(30));
                    }
                }
            });
            if (ok) // otherwise the copy is the only one left
            {
                step("copy deleted", () => Directory.Delete(backup, true));
            }
            return ActionResult.Success;
        }

        [CustomAction]
        public static ActionResult UpgradeCleanup(Session session)
        {
            string backup = BackupFolder(session["CustomActionData"]);
            for (int i = 0; Directory.Exists(backup) && i < 5; i++)
            {
                try
                {
                    Directory.Delete(backup, true);
                }
                catch (Exception e)
                {
                    session.Log("UpgradeCleanup: " + e.Message);
                    Thread.Sleep(500);
                }
            }
            return ActionResult.Success;
        }

        // "configure" makes a new certificate when the old one is about to
        // expire, and removes the old one from the trusted roots.
        static void RestoreTrust(string currentFile, string savedFile)
        {
            if (!File.Exists(savedFile))
            {
                return;
            }
            X509Certificate2 saved = new X509Certificate2(savedFile);
            X509Store store = new X509Store(StoreName.Root, StoreLocation.LocalMachine);
            store.Open(OpenFlags.ReadWrite);
            try
            {
                if (File.Exists(currentFile))
                {
                    X509Certificate2 current = new X509Certificate2(currentFile);
                    if (current.Thumbprint != saved.Thumbprint)
                    {
                        store.Remove(current);
                    }
                }
                store.Add(saved);
            }
            finally
            {
                store.Close();
            }
        }

        static RegistryKey LocalMachine()
        {
            return RegistryKey.OpenBaseKey(RegistryHive.LocalMachine, RegistryView.Registry64);
        }

        static void Need(Session session, string exe, string args)
        {
            string output;
            int code = Run(session, exe, args, out output);
            if (code != 0)
            {
                throw new IOException(exe + " exited with " + code.ToString(CultureInfo.InvariantCulture) + ": " + output.Trim());
            }
        }

        // Runs one of Windows' own programs from System32.
        static int Run(Session session, string exe, string args, out string output)
        {
            ProcessStartInfo psi = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, exe), args);
            psi.UseShellExecute = false;
            psi.CreateNoWindow = true;
            psi.RedirectStandardOutput = true;
            psi.RedirectStandardError = true;
            using (Process p = Process.Start(psi))
            {
                var stderr = p.StandardError.ReadToEndAsync();
                output = p.StandardOutput.ReadToEnd();
                p.WaitForExit();
                output += stderr.Result;
                return p.ExitCode;
            }
        }

        // One command-line argument, as Windows programs (and Go) split them.
        static string Quote(string s)
        {
            s = s ?? "";
            StringBuilder b = new StringBuilder("\"");
            int slashes = 0;
            foreach (char c in s)
            {
                if (c == '\\')
                {
                    slashes++;
                    continue;
                }
                if (c == '"')
                {
                    b.Append('\\', slashes * 2 + 1);
                }
                else
                {
                    b.Append('\\', slashes);
                }
                slashes = 0;
                b.Append(c);
            }
            b.Append('\\', slashes * 2);
            return b.Append('"').ToString();
        }
    }
}
