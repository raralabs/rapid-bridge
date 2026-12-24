"use strict";
(() => {
// h`...` escapes every value put into it, unless it came from h itself. All
// markup on this page is made with it, so names from the catalog are only
// ever text.
class Html { constructor(s) { this.s = s; } toString() { return this.s; } }
const esc = v => String(v).replace(/[&<>"']/g, c => "&#" + c.charCodeAt(0) + ";");
const put = v => v == null || v === false || v === true ? "" : Array.isArray(v) ? v.map(put).join("") : v instanceof Html ? v.s : esc(v);
const h = (t, ...v) => new Html(t.reduce((a, s, i) => a + put(v[i - 1]) + s));

const icon = (d, s = 18, w = 1.8) => new Html(`<svg width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`);
const I = {
  power: '<path d="M12 3v9"/><path d="M6.6 6.8a8 8 0 1 0 10.8 0"/>', home: '<path d="M4 11l8-7 8 7v9h-5v-6H9v6H4z"/>',
  apps: '<rect x="4" y="4" width="16" height="13" rx="1.5"/><path d="M9 21h6M12 17v4"/>', bank: '<path d="M3 9l9-5 9 5M5 9v9M10 9v9M14 9v9M19 9v9M3 20h18"/>',
  gear: '<path d="M4 7h10M18 7h2M4 17h2M10 17h10"/><circle cx="16" cy="7" r="2"/><circle cx="8" cy="17" r="2"/>', tick: '<path d="M5 12.5l4.5 4.5L19 7.5"/>',
  left: '<path d="M15 5l-7 7 7 7"/>', right: '<path d="M9 5l7 7-7 7"/>', shield: '<path d="M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6z"/>',
  find: '<circle cx="11" cy="11" r="6"/><path d="M16 16l4 4"/>', plus: '<path d="M12 6v12M6 12h12"/>', warn: '<path d="M12 4 2.8 20h18.4z"/><path d="M12 10v4.5M12 17.4v.1"/>',
};
const plural = (n, w) => n + " " + w + (n === 1 ? "" : "s");
const lower = s => String(s).toLowerCase();
const byName = (x, y) => x.name.localeCompare(y.name);
const initials = n => { const w = n.replace(/ (Bank|Ltd|Limited)\b.*$/i, "").split(/[\s._-]+/).filter(Boolean); return (w.length > 1 ? w[0][0] + w[1][0] : (w[0] || "?").slice(0, 2)).toUpperCase(); };

// b is a button. "adm" in its class shows the shield: Windows may ask.
const b = (text, act, cls = "", v = "", off = false) => {
  const mine = U.busy === act + "|" + v;
  return h`<button class="btn ${cls}" data-a="${act}" data-v="${v}" ${off || U.busy ? new Html("disabled") : ""}>${mine ? h`<i class="spin"></i>` : cls.includes("adm") ? icon(I.shield, 15) : ""}${text}</button>`;
};
const link = (text, act, v = "") => h`<button class="link" data-a="${act}" data-v="${v}">${text}</button>`;
const back = (text, to) => h`<button class="back" data-a="go" data-v="${to}">${icon(I.left, 14, 2.2)}${text}</button>`;
const pic = (x, s = 36) => h`<span class="lg" style="width:${s}px;height:${s}px;font-size:${Math.round(s * .36)}px">${L[x.logo] ? h`<img src="${L[x.logo]}" alt="">` : initials(x.name)}</span>`;
const head = (title, sub, right, logo) => h`<div class="head">${logo}<div><h3 tabindex="-1">${title}</h3>${sub && h`<p>${sub}</p>`}</div>${right}</div>`;
const page = (body, foot) => h`<section class="pane"><div class="body">${body}</div>${foot && h`<div class="foot">${foot}</div>`}</section>`;
const added = () => h`<span class="st"><span class="ok">${icon(I.tick, 15, 2.4)}</span> Added</span>`;

let V = null;     // the PC as Go sees it (viewState in desk.go)
const L = {};     // logos: SHA-256 to a data: address
const fresh = () => ({ q: "", pick: [], res: {}, man: { on: false, portal: "", code: "" }, sel: "", slug: "", all: false, others: false, newKeys: null, edit: null, net: false });
const U = { route: "home", app: "", bank: "", busy: "", dlg: null, toast: "", days: "365", failed: null, marks: {}, ret: false, allTodo: false, first: "", guide: false, start: false, denied: false, result: null, un: "all", files: [], ...fresh() };

const own = code => V.banks.find(x => lower(x.code) === lower(code));
const listed = code => V.catalog.banks.find(x => lower(x.code) === lower(code));
const theApp = slug => V.apps.find(a => a.slug === slug);
const client = slug => V.catalog.clients.find(c => c.slug === slug);
const offerOf = (offers, code) => (offers || []).find(o => lower(o.code) === lower(code));

const over = a => a.until !== "" && a.days < 0;
const soon = a => a.until !== "" && a.days <= 30;
const left = a => a.days === 0 ? "Last day" : plural(a.days, "day") + " left";
const due = a => soon(a) && h`<span class="due ${over(a) ? "bad" : ""}">${icon(I.warn, 16, 2)}${over(a) ? "Keys expired" : left(a)}</span>`;
const validity = a => a.until === "" ? "The date its keys expire isn't known" : over(a) ? "Keys expired on " + a.until : "Keys valid until " + a.until;
const byExpiry = (x, y) => (x.until === "") - (y.until === "") || x.days - y.days || byName(x, y);
const newAt = offers => (offers || []).filter(o => o.new && !o.ended).map(o => own(o.code)).filter(Boolean);
const newTag = offers => { const n = newAt(offers); return n.length > 0 && h`<span class="new">New at ${n.length === 1 ? n[0].name : plural(n.length, "bank")}</span>`; };

const hit = x => lower(x.name).includes(lower(U.q.trim())) || lower(x.code || "").includes(lower(U.q.trim()));
const search = (n, label) => n > 8 && h`<label class="find">${icon(I.find, 16)}<input data-i="q" type="search" placeholder="Search ${plural(n, "bank")}" aria-label="${label}" value="${U.q}"></label>`;
const noHit = () => h`<div class="row"><span class="t muted">No bank called "${U.q.trim()}" here.</span></div>`;

// unknown is shown where the setup can't be read: the bridge is stopped and
// was never seen running by this window.
const unknown = what => h`<div class="box"><p>${what} appear here once Rapid Bridge is running.</p>${b("Start Rapid Bridge", "start", "p", "", V.service !== "stopped")}</div>`;
const asof = () => V.asof && h`<p class="muted" style="margin-top:14px">Rapid Bridge is stopped. This is what it had on ${V.asof}.</p>`;

function todo() {
  const r = [];
  for (const k of V.banks) if (!k.hasKeys) r.push(["b", `Get ${k.name}'s keys`, "Rapid Bridge doesn't have them, so programs can't use this bank.", b("Get keys", "getKeys", "s adm", k.code)]);
  for (const a of [...V.apps].sort(byExpiry)) if (soon(a))
    r.push([over(a) ? "b" : "", `Renew the keys for ${a.name}`, over(a) ? `They stopped working on ${a.until}.` : a.days === 0 ? "They stop working today." : `They stop working on ${a.until}, in ${plural(a.days, "day")}.`, b("Renew keys", "renew", "s", a.slug)]);
  return r;
}

const R = {
  home() {
    const failed = U.failed && V.service === "stopped" ? U.failed : null;
    const m = failed ? ["err", "Try again", "Rapid Bridge could not start", failed.failed === "port" ? `Another program is using port ${V.port}, which Rapid Bridge needs.` : "The log says why."] : {
      running: ["on", "Stop", "Rapid Bridge is running", "Programs on this PC can reach your banks."],
      starting: ["wait", "Starting", "Starting Rapid Bridge", ""], stopping: ["wait", "Stopping", "Stopping Rapid Bridge", ""],
      missing: ["err", "Try again", "Rapid Bridge's service is missing", "Install Rapid Bridge again. Your banks and keys stay as they are."],
    }[V.service] || ["", "Start", "Rapid Bridge is stopped", "Programs on this PC can't reach your banks until it is started."];
    const top = h`<div class="hero"><button class="power ${m[0]}" data-a="power" ${m[0] === "wait" || U.busy ? new Html("disabled") : ""}><span>${icon(I.power, 44, 2)}</span>${m[1]}</button>
      <div aria-live="polite"><h3 tabindex="-1">${m[2]}</h3>${m[3] && h`<p>${m[3]}</p>`}${failed && h`<div class="btns" style="margin-top:0">${failed.failed === "port" && failed.free && b(`Use port ${failed.free} instead`, "usePort", "p adm")}${b("Open the log", "log", "adm")}</div>`}</div></div>`;
    if (!V.known) return page(h`${top}${V.service === "stopped" && !failed && h`<p class="muted">Your banks and applications appear here once it is running.</p>`}`);
    if (!V.banks.length && !V.apps.length)
      return page(h`${top}<h4>Set up</h4><div class="list"><div class="row"><div class="t"><b>Add your banks</b></div><div class="act">${b("Add banks", "go", "p", "banksAdd")}</div></div>
        <div class="row"><div class="t"><b>Add the application that will use them</b></div><div class="act">${b("Add application", "go", "", "appsAdd")}</div></div></div>`);
    const t = todo(), show = U.allTodo || t.length <= 3 ? t : t.slice(0, 2);
    const col = (title, add, route, rows, n) => h`<section><div class="colh"><b>${title}</b>${link("Add", "go", add)}</div>${n ? h`<div class="list mini">${rows}${n > 5 && h`<div class="row slim">${link(`See all ${n}`, "go", route)}</div>`}</div>` : h`<p class="muted">None yet</p>`}</section>`;
    const banks = [...V.banks].sort((x, y) => x.hasKeys - y.hasKeys || byName(x, y)), apps = [...V.apps].sort(byExpiry);
    return page(h`${top}${t.length > 0 && h`<h4>To do</h4><div class="list attn">${show.map(r => h`<div class="row ${r[0]}"><div class="t"><b>${r[1]}</b><small>${r[2]}</small></div><div class="act">${r[3]}</div></div>`)}${show.length < t.length && h`<div class="row n slim">${link(`Show all ${t.length}`, "allTodo")}</div>`}</div>`}
      <div class="two">${col("Banks", "banksAdd", "banks", banks.slice(0, 5).map(k => h`<button class="row open" data-a="bank" data-v="${k.code}">${pic(k, 28)}<span class="t"><b>${k.name}</b></span>${!k.hasKeys && h`<span class="st bad">Keys missing</span>`}</button>`), banks.length)}
      ${col("Applications", "appsAdd", "apps", apps.slice(0, 5).map(a => h`<button class="row open" data-a="app" data-v="${a.slug}">${pic(a, 28)}<span class="t"><b>${a.name}</b></span>${due(a) || newTag(a.offers)}</button>`), apps.length)}</div>${asof()}`);
  },

  banks() {
    if (!V.known) return page(h`${head("Banks")}${unknown("Your banks")}`);
    if (!V.banks.length) return page(h`${head("Banks")}<div class="box"><p>Add every bank that programs on this PC will use.${V.catalog.banks.length > 0 && " You can pick several at once."}</p>${b("Add banks", "go", "p", "banksAdd")}</div>`);
    const l = [...V.banks].sort((x, y) => x.hasKeys - y.hasKeys || byName(x, y)), f = l.filter(hit);
    return page(h`${head("Banks", "", b("Add banks", "go", "p", "banksAdd"))}${search(l.length, "Search your banks")}<div class="list">${f.length ? f.map(k => h`<button class="row open" data-a="bank" data-v="${k.code}">${pic(k)}<span class="t"><b>${k.name}</b><small>${k.portal}</small></span>${!k.hasKeys && h`<span class="st bad">Keys missing</span>`}${icon(I.right, 16)}</button>`) : noHit()}</div>${asof()}`);
  },

  bank() {
    const k = own(U.bank);
    if (!k) return R.banks();
    return page(h`${back("Banks", "banks")}${head(k.name, k.portal, "", pic(k, 48))}<h4>The bank's keys</h4>${!k.hasKeys ? h`<div class="box bad"><p>Rapid Bridge doesn't have this bank's keys, so programs can't use it.</p>${b("Get keys", "getKeys", "p adm", k.code)}</div>`
      : !k.fp ? h`<p>Rapid Bridge has this bank's keys. ${V.service === "running" ? "They could not be read." : "Start Rapid Bridge to see them."}</p>`
      : h`<dl><dt>Received</dt><dd>${k.received}</dd><dt>Fingerprint</dt><dd>${k.fp}</dd></dl><div class="btns" style="margin-top:14px">${b("View keys", "go", "", "bankKeys")}${b("Check for new keys", "checkKeys", "", k.code)}</div>`}`);
  },

  bankKeys() {
    const k = own(U.bank);
    if (!k || !k.fp) return R.bank();
    const one = (title, what, text, v) => h`<h4>${title}</h4><p class="muted" style="margin:-4px 0 8px">${what}</p><div class="key"><code>${text}</code>${b("Copy", "copyBank", "s", v)}</div>`;
    return page(h`${back(k.name, "bank")}${head(`${k.name}'s keys`, `Received ${k.received} from ${k.portal}`, "", pic(k, 48))}
      ${U.newKeys ? h`<div class="box warn"><p><b style="font-weight:500">The bank has new keys</b></p><p>Banks replace their keys from time to time. Until you use the new ones, requests to ${k.name} fail. Your own keys don't change, and there is nothing to upload.</p>
        <dl style="grid-template-columns:110px 1fr;margin-bottom:12px"><dt>Now on this PC</dt><dd>${k.fp}</dd><dt>New</dt><dd>${U.newKeys}</dd></dl><p>If you didn't expect this, ask the bank to confirm the new fingerprint first.</p>${b("Use the new keys", "useKeys", "p adm", k.code)}</div>`
      : h`<dl><dt>Fingerprint</dt><dd><span class="fp">${k.fp}</span></dd></dl>`}
      ${one("RSA public key", "Encrypts what Rapid Bridge sends to the bank.", k.rsa, "rsa")}${one("Ed25519 public key", "Checks that replies come from the bank.", k.ed25519, "ed25519")}
      <div class="btns">${b("Copy both", "copyBank", "", "both")}${b("Check for new keys", "checkKeys", "", k.code)}</div>`);
  },

  banksAdd() {
    const c = V.catalog, busy = Object.values(U.res).some(r => r.s !== "fail"), bare = c.state === "off" || (!c.banks.length && c.state === "none"), man = U.man.on || bare;
    const ready = !man || (U.man.portal.trim() && U.man.code.trim()), n = U.pick.length + (man && U.man.portal.trim() && U.man.code.trim() ? 1 : 0);
    const row = k => {
      const r = U.res[k.code];
      if (own(k.code)) return h`<div class="row off"><span class="sp"></span>${pic(k)}<span class="t"><b>${k.name}</b><small>${k.portal}</small></span>${added()}</div>`;
      const box = r && r.s === "busy" ? h`<span class="sp"><i class="spin"></i></span>` : r && r.s === "wait" ? h`<span class="sp"></span>` : h`<input type="checkbox" data-a="pick" data-v="${k.code}" ${U.pick.includes(k.code) ? new Html("checked") : ""} ${busy ? new Html("disabled") : ""}>`;
      return h`<label class="row">${box}${pic(k)}<span class="t"><b>${k.name}</b><small class="${r && r.s === "fail" ? "bad" : ""}">${!r ? k.portal : r.s === "busy" ? "Getting the bank's keys" : r.s === "wait" ? "Waiting" : r.text}</small></span>${r && r.s === "fail" && h`<span class="act">${b("Try again", "tryBank", "s adm", k.code, busy)}</span>`}</label>`;
    };
    const rank = k => U.res[k.code] || k.code === U.first ? 0 : 1, all = [...c.banks].sort((x, y) => rank(x) - rank(y) || byName(x, y)), f = all.filter(hit), mr = U.res["\u0000typed"];
    const doing = Object.values(U.res).filter(r => r.s !== "fail").length;
    const failed = Object.values(U.res).some(r => r.s === "fail");
    const foot = busy ? h`<div class="l"><i class="spin"></i>Adding ${plural(doing, "bank")}</div>`
      : h`${U.guide && (V.banks.length ? n > 0 && b("Next without them", "go", "", "appsAdd") : b("Skip for now", "go", "", "appsAdd"))}${n ? b(n === 1 ? "Add 1 bank" : `Add ${n} banks`, "addBanks", "p adm", "", !ready)
        : U.ret ? b("Done", "done", "p") : U.guide && V.banks.length ? b("Next", "go", "p", "appsAdd") : b("Add banks", "addBanks", "p adm", "", true)}`;
    return page(h`${!U.ret && !U.guide && back("Banks", "banks")}${head("Add your banks", bare ? "Your bank gives you both of these." : "Pick every bank that programs on this PC will use.")}
      ${c.state === "loading" && h`<p class="muted"><i class="spin"></i> Loading the list of banks</p>`}
      ${c.state === "none" && h`<div class="box warn"><p>The list of banks didn't load. Check the internet connection. You can still add a bank yourself below.</p>${b("Try again", "reload", "s")}</div>`}
      ${c.state === "stale" && h`<div class="box line"><p>This list is from ${c.read}. The current one didn't load.</p>${b("Try again", "reload", "s")}</div>`}
      ${!bare && h`<div class="bar2">${search(all.length, "Search all banks") || h`<span></span>`}${b(man ? "Close" : "My bank isn't listed", "man", "", "", busy)}</div>`}
      ${man && h`<div class="box">${!bare && h`<p>The bank gives you both of these.</p>`}<div class="fields" style="padding:0"><label class="f"><span>Portal address</span><input data-i="man.portal" spellcheck="false" autocomplete="off" placeholder="https://portal.yourbank.com" value="${U.man.portal}"></label><label class="f"><span>Bank code</span><input data-i="man.code" spellcheck="false" autocomplete="off" placeholder="yourbank" value="${U.man.code}"></label></div>${mr && h`<p class="${mr.s === "fail" ? "bad" : "muted"}" style="margin-top:10px">${mr.s === "fail" ? mr.text : "Getting the bank's keys"}</p>`}</div>`}
      ${U.guide && failed && !busy && h`<div class="box">${U.edit ? h`${net(U.edit)}${b("Save", "saveNet", "p s adm")}` : h`<p>If your company uses a proxy server, enter it here and try again.</p>${b("Connection settings", "edit", "s")}`}</div>`}
      ${!bare && c.banks.length > 0 && h`<div class="list">${f.length ? f.map(row) : noHit()}</div>`}`,
    h`${n > 0 && !busy && !bare && h`<div class="l">${n} picked</div>`}${foot}`);
  },

  apps() {
    if (!V.known) return page(h`${head("Applications")}${unknown("Your applications")}`);
    if (!V.apps.length) return page(h`${head("Applications")}<div class="box"><p>Add the program on this PC that will use your banks.</p>${b("Add application", "go", "p", "appsAdd")}</div>`);
    return page(h`${head("Applications", "", b("Add application", "go", "p", "appsAdd"))}<div class="list">${[...V.apps].sort(byExpiry).map(a => h`<button class="row open ${over(a) ? "gone0" : soon(a) ? "soon" : ""}" data-a="app" data-v="${a.slug}">${pic(a)}<span class="t"><b>${a.name}</b><small>${validity(a)}</small></span>${due(a)}${newTag(a.offers)}${icon(I.right, 16)}</button>`)}</div>${asof()}`);
  },

  app() {
    const a = theApp(U.app);
    if (!a) return R.apps();
    const warn = soon(a) && h`<div class="box alert ${over(a) ? "bad" : "warn"}" role="status">${icon(I.warn, 26, 2)}<div class="t"><b>${over(a) ? `Keys expired on ${a.until}` : a.days === 0 ? "Keys expire today" : `Keys expire in ${plural(a.days, "day")}, on ${a.until}`}</b>${over(a) ? `${a.name} can't use your banks until you renew them and upload the new ones.` : "Renew them and upload the new ones before then, or it can't use your banks."}</div>${b("Renew keys", "renew", "p", a.slug)}</div>`;
    return page(h`${back("Applications", "apps")}${head(a.name, soon(a) ? "" : validity(a), !soon(a) && b("Renew keys", "renew", "", a.slug), pic(a, 48))}${warn}
      ${!over(a) && h`<h4>Upload its keys to a bank</h4>${uploads(a, 5)}`}
      ${a.file && h`<h4>File</h4><dl><dt>Name</dt><dd>${a.file}</dd><dt>${a.found ? "Found in" : "Not found in"}</dt><dd>${a.found ? a.found.replace(/[\\/][^\\/]*$/, "") : V.folder}</dd></dl><div class="btns" style="margin-top:14px">${a.found && b("Show in folder", "showFile", "", a.slug)}${b(a.found ? "Download again" : "Download", "download", "", a.slug)}</div>`}
      ${a.installer && h`<h4>Installer</h4>${a.ran && a.ran !== a.version ? h`<p>Version ${a.version} is out. You installed ${a.ran} from here.</p>` : ""}<div class="btns" style="margin-top:14px">${b(a.ran ? a.ran === a.version ? "Install again" : "Update" : "Install", "runInstaller", a.ran === a.version ? "adm" : "p adm", a.slug)}</div>${U.busy === "runInstaller|" + a.slug && h`<p class="muted">Downloading it, then its own window opens. Finish there.</p>`}`}
      ${a.how && h`<h4>How to use it</h4><p style="white-space:pre-line">${a.how}</p>`}
      <h4>Details</h4><dl><dt>Application slug</dt><dd>${a.slug}</dd></dl>${asof()}`);
  },

  appsAdd() {
    const c = V.catalog, mine = x => !x.offers || x.offers.some(o => !o.ended && own(o.code)), none = x => x.offers && !x.offers.some(o => !o.ended), busy = U.busy.startsWith("addApp"), sel = client(U.sel);
    const list = [...c.clients].sort((x, y) => none(x) - none(y) || !!theApp(x.slug) - !!theApp(y.slug) || mine(y) - mine(x) || byName(x, y));
    const row = x => {
      const has = theApp(x.slug);
      if (has || none(x) || !x.usable) return h`<div class="row off"><span class="sp"></span>${pic(x)}<span class="t"><b>${x.name}</b><small>${x.about}</small></span>${has ? added() : h`<span class="st">${x.usable ? "Not available yet" : "Needs a newer Rapid Bridge"}</span>`}</div>`;
      return h`<label class="row"><input type="radio" name="sel" data-a="sel" data-v="${x.slug}" ${U.sel === x.slug ? new Html("checked") : ""} ${busy ? new Html("disabled") : ""}>${pic(x)}<span class="t"><b>${x.name}</b><small>${[x.about, x.needs].map(t => t && !/[.!?]$/.test(t) ? t + "." : t).concat(x.publisher && "From " + x.publisher + ".").filter(Boolean).join(" ")}</small></span>${V.banks.length > 0 && !mine(x) ? h`<span class="st muted">Needs another bank</span>` : newTag(x.offers)}</label>`;
    };
    return page(h`${!U.guide && back("Applications", "apps")}${head("Add an application")}
      ${c.state === "loading" && h`<p class="muted"><i class="spin"></i> Loading the list of applications</p>`}
      ${c.state === "none" && h`<div class="box warn"><p>The list of applications didn't load. Check the internet connection. You can still add one yourself below.</p>${b("Try again", "reload", "s")}</div>`}
      ${c.state === "stale" && h`<div class="box line"><p>This list is from ${c.read}. The current one didn't load.</p>${b("Try again", "reload", "s")}</div>`}
      <div class="list">${list.map(row)}
      <label class="row"><input type="radio" name="sel" data-a="sel" data-v="?" ${U.sel === "?" ? new Html("checked") : ""} ${busy ? new Html("disabled") : ""}><span class="lg plus" style="width:36px;height:36px">${icon(I.plus, 18)}</span><span class="t"><b>Another application</b><small>Any program your bank supports, such as your accounting or ERP software.</small></span></label>
      ${U.sel === "?" && h`<div class="fields one" style="padding-left:96px"><label class="f"><span>Application slug</span><input data-i="slug" spellcheck="false" autocomplete="off" value="${U.slug}"><em>In your bank's portal, open the business, then Applications.</em></label></div>`}</div>
      ${sel && sel.installer && h`<div class="save"><span><span class="muted">Its installer (${sel.size}) opens after its keys are made.</span></span>${sel.info && b("More about it", "info", "s", sel.slug)}</div>`}
      ${sel && !sel.installer && h`<div class="save"><span><span class="muted">Save ${sel.file} (${sel.size}) in</span> ${V.folder}</span>${sel.info && b("More about it", "info", "s", sel.slug)}${b("Change folder", "folder", "s")}</div>`}`,
    h`${busy && h`<div class="l"><i class="spin"></i>${U.busy === "addApp|download" ? "Downloading" : U.busy === "addApp|install" ? "Downloading, then its installer opens. Finish there." : "Making the keys"}</div>`}${U.guide && !busy && h`<div class="l">${b("Back", "go", "", "banksAdd")}</div>${b("Skip for now", "go", "", "finish")}`}${b("Add application", "addApp", "p adm", "", !U.sel || (U.sel === "?" && !U.slug.trim()))}`);
  },

  upload() {
    const a = theApp(U.app);
    if (!a) return missingApp("Upload keys");
    if (over(a)) return U.ret || U.guide ? page(h`${head(a.name, "", "", pic(a, 48))}<div class="box alert bad" role="status">${icon(I.warn, 26, 2)}<div class="t"><b>Keys expired on ${a.until}</b>Renew them first, then upload the new ones.</div>${b("Renew keys", "renew", "p", a.slug)}</div>`, U.guide ? b("Next", "go", "p", "finish") : b("Close", "done")) : R.app();
    return page(h`${!U.ret && !U.guide && back(a.name, "app")}${head(`Upload the keys for ${a.name}`, "On each bank's page, log in, check that the fingerprint is the same, and click Upload.", "", pic(a, 48))}${uploads(a, 99)}`, U.guide ? h`${b("Add another application", "go", "", "appsAdd")}${b("Next", "go", "p", "finish")}` : b("Done", "done", "p"));
  },

  renew() {
    const a = theApp(U.app);
    if (!a) return missingApp("Renew keys");
    return page(h`${!U.ret && !U.guide && back(a.name, "app")}${head("Renew the keys for " + a.name, "", "", pic(a, 48))}
      <p>${a.until === "" ? "" : over(a) ? `The keys it has now stopped working on ${a.until}. ` : `The keys it has now work until ${a.until}. `}Rapid Bridge makes new ones, and you upload them to each bank where you use it.${!over(a) && " Until a bank has the new keys, the old ones keep working there."}</p>
      <label class="f" style="display:block;max-width:220px;margin-top:18px"><span>New keys are valid for</span><select data-i="days">${[["365", "1 year"], ["182", "6 months"], ["91", "3 months"]].map(o => h`<option value="${o[0]}" ${U.days === o[0] ? new Html("selected") : ""}>${o[1]}</option>`)}</select></label>`,
    h`${b("Cancel", U.ret ? "done" : "go", "", U.ret ? "" : U.guide ? "finish" : "app")}${b("Make new keys", "makeNew", "p adm", a.slug)}`);
  },

  settings() {
    const e = U.edit;
    return page(h`${head("Settings")}<div class="list">
      <label class="row"><span class="t"><b>Start with Windows</b><small>When this is off, it runs only after you or a program starts it.</small></span>${U.busy.startsWith("startWin") ? h`<i class="spin"></i>` : icon(I.shield, 15)}<input type="checkbox" data-a="startWin" ${V.startWin ? new Html("checked") : ""} ${U.busy ? new Html("disabled") : ""}></label>
      <label class="row"><span class="t"><b>Icon near the clock</b><small>Shows whether Rapid Bridge is running. Hiding it doesn't stop anything.</small></span>${U.busy === "icon|" && h`<i class="spin"></i>`}<input type="checkbox" data-a="icon" ${V.icon ? new Html("checked") : ""} ${U.busy ? new Html("disabled") : ""}></label>
      <div class="row"><div class="t"><b>Connection</b><small>${V.proxy ? `Internet through ${V.proxy.replace(/^http:\/\//, "").replace(/^([^@/]*)@/, "")}` : "Internet with no proxy"}. Programs on this PC use port ${V.port}.</small></div><div class="act">${b(e ? "Close" : "Change", "edit", "s")}</div></div>
      ${e && h`<div style="padding:0 14px 14px">${net(e)}${b(V.service === "running" ? "Save and restart" : "Save", "saveNet", "p s adm")}</div>`}</div>
      <h4>Details</h4><dl><dt>Version</dt><dd>${V.version}</dd><dt>Address on this PC</dt><dd>${V.address}</dd>${V.certUntil && h`<dt>Certificate</dt><dd>Valid until ${V.certUntil}</dd>`}<dt>Banks and keys</dt><dd>${V.home}</dd></dl>
      <div class="btns" style="margin-top:16px">${b("Open the log", "log", "adm")}${b("Uninstall Rapid Bridge", "go", "dt", "uninstall")}</div>`);
  },

  install() {
    const s = V.setup, fresh = s.mode === "new", no = U.denied && denied();
    const mid = (title, text, btns) => page(h`<div class="mid"><img class="logo" src="${LOGO}" alt="Rapid">${head(title)}<p>${text}</p>${no}<div class="btns">${btns}</div></div>`);
    if (s.mode === "newer") return mid("A newer Rapid Bridge is already installed", `This PC has version ${s.old}, and this installer has ${s.new}. There is nothing to install.`, h`${b("Open Rapid Bridge", "openApp", "p")}${b("Close", "done")}`);
    if (s.mode === "same") return mid(`Rapid Bridge ${s.old} is already installed`, "If something isn't working, install it again. Your banks, keys and settings stay as they are.", h`${b("Open Rapid Bridge", "openApp", "p")}${b("Install again", "install", "adm")}`);
    return page(h`<div class="center"><img class="mark" src="${ICON}" alt=""><h3 tabindex="-1">${fresh ? "Rapid Bridge" : "Update Rapid Bridge"}</h3>
      <p>${fresh ? "Lets programs on this PC talk to your banks." : `Version ${s.old} is on this PC. Your banks, keys and settings stay as they are.`}</p>${no}
      ${b(U.denied ? "Try again" : fresh ? "Install" : `Update to ${s.new}`, "install", "p big adm")}
      ${fresh && h`<label class="chk"><input type="checkbox" data-a="startOn" ${U.start ? new Html("checked") : ""}><span>Start with Windows</span></label>
      <div class="net">${link(U.net ? "Hide connection settings" : "Connection settings", "net")}${U.net && h`<div>${net(U.edit)}</div>`}</div>`}</div>`, h`<div class="l">Version ${s.new}</div>`);
  },
  installing() {
    const t = { new: "Installing Rapid Bridge", update: "Updating Rapid Bridge", same: "Installing Rapid Bridge again" }[V.setup.mode];
    return page(h`<div class="center"><img class="mark" src="${ICON}" alt=""><h3 tabindex="-1">${t}</h3>${bar()}${V.setup.mode !== "new" && h`<p>Programs on this PC can't reach your banks until this finishes.</p>`}</div>`, h`<button class="btn" data-a="cancelInstall" data-v="" ${!P.permitted || P.stopping ? new Html("disabled") : ""}>Cancel</button>`);
  },
  installed() {
    const s = V.setup;
    return page(h`<div class="mid"><img class="logo" src="${LOGO}" alt="Rapid">${head(s.mode === "same" ? "Rapid Bridge was installed again" : `Rapid Bridge is updated to ${s.new}`)}<p>Your banks, keys and settings are as they were.</p>${reboot()}<div class="btns">${b("Open Rapid Bridge", "openApp", "p")}${b("Close", "done")}</div></div>`);
  },
  installFail() {
    const s = V.setup, r = U.result;
    return page(h`<div class="center"><img class="mark" src="${ICON}" alt=""><h3 tabindex="-1">Rapid Bridge was not ${({ new: "installed", update: "updated", same: "installed again" })[s.mode]}</h3><div class="box bad"><p>${r.problem.split("\n\nTechnical detail: ")[0]}</p>
      <p>${s.mode === "new" ? "Everything was put back as it was." : `Rapid Bridge ${s.old} is still installed, with its banks, keys and settings.`} If it happens again, send the log to your IT team or to Rara Labs.</p></div>${b("Try again", "install", "p big adm")}</div>`, h`${r.log && h`<div class="l">${b("Open the log", "setupLog")}</div>`}${b("Close", "done")}`);
  },

  // finish is the last page after a new install.
  finish() {
    const on = V.service === "running", any = V.apps.length || V.banks.length;
    return page(h`${head(any ? "Rapid Bridge is set up" : "Rapid Bridge is installed")}${V.apps.length ? h`<div class="list">${[...V.apps].sort(byName).map(a => h`<div class="row">${pic(a)}<div class="t"><b>${a.name}</b><small>${a.found ? `Saved in ${folderOf(a.found)}` : a.installer && !a.ran ? "Its keys are ready. It isn't installed yet." : a.installer ? "Installed." : "Its keys are ready."}</small>${a.how && h`<small style="margin-top:4px;white-space:pre-line">${a.how}</small>`}</div><div class="act">${V.banks.length > 0 && b("Upload keys", "upload", "s", a.slug)}${a.installer && !a.ran && b("Install", "runInstaller", "s adm", a.slug)}${a.found && b("Show in folder", "showFile", "s", a.slug)}</div></div>`)}</div>`
      : h`<p>${V.banks.length ? "Add an application when you know which program will use your banks." : "Add your banks and applications when you have their details."}</p>`}
      <p style="margin-top:20px">${on ? `Rapid Bridge is running${V.startWin ? ", and starts with Windows" : ""}.` : "Rapid Bridge is stopped. Start it now, or when you need it."}</p>${reboot()}`,
    on ? b("Finish", "openApp", "p") : h`${b("Not now", "openApp")}${b("Start Rapid Bridge", "startOpen", "p")}`);
  },

  uninstall() {
    const files = V.apps.filter(a => a.found), names = V.apps.map(a => a.name), list = names.length > 3 ? plural(names.length, "application") : names.length > 1 ? names.slice(0, -1).join(", ") + " and " + names[names.length - 1] : names[0], gone = !V.known ? "your banks, the settings, and every application's private keys" : (V.banks.length ? plural(V.banks.length, "bank") + (V.apps.length ? ", " : " and ") : "") + "the settings" + (V.apps.length ? `${V.banks.length ? "," : ""} and the private keys of ${list}` : "");
    const pick = (v, title, text) => h`<label class="row"><input type="radio" name="un" data-a="un" data-v="${v}" ${U.un === v ? new Html("checked") : ""}><span class="t"><b>${title}</b><small>${text}</small></span></label>`;
    return page(h`${!U.ret && back("Settings", "settings")}${head("Uninstall Rapid Bridge", "Programs on this PC won't be able to reach your banks.")}${U.denied && denied()}
      <div class="list">${pick("all", "Remove everything", `Deletes ${gone}.${V.known && !V.apps.length ? "" : " Deleted keys can't be brought back. To use Rapid Bridge here again, you make new keys and upload them to each bank."}`)}
      ${pick("keep", "Keep my banks and keys", `Choose this if you plan to install Rapid Bridge again. They stay in ${V.home}.`)}</div>
      ${files.length > 0 && h`<h4>Files you may have worked in</h4><p class="muted" style="margin-top:-4px">These are kept. Tick a file to move it to the Recycle Bin.</p><div class="list">${files.map(a => h`<label class="row"><input type="checkbox" data-a="file" data-v="${a.slug}" ${U.files.includes(a.slug) ? new Html("checked") : ""}><span class="t"><b>${a.found.replace(/^.*[\\/]/, "")}</b><small>${folderOf(a.found)}</small></span></label>`)}</div>`}`,
    h`${b("Cancel", U.ret ? "done" : "go", "", U.ret ? "" : "settings")}${b(U.un === "all" ? "Uninstall and delete keys" : "Uninstall and keep keys", "uninstall", U.un === "all" ? "d adm" : "p adm")}`);
  },
  uninstalling() { return page(h`<div class="mid">${head("Uninstalling Rapid Bridge")}${bar()}</div>`); },
  uninstallFail() {
    return page(h`<div class="mid">${head("Rapid Bridge was not uninstalled")}<div class="box bad"><p>${U.result.problem}</p><p>It is still on this PC, with its banks and keys. If it happens again, send the log to your IT team or to Rara Labs.</p></div><div class="btns">${b("Try again", "uninstall", "p adm")}${U.result.log && b("Open the log", "setupLog")}${b("Close", "done")}</div></div>`);
  },
  uninstalled() {
    const r = U.result, had = V.apps.some(a => a.found) && !r.moved && !(r.stuck || []).length;
    return page(h`<div class="mid">${head("Rapid Bridge is uninstalled")}
      ${r.left ? h`<div class="box warn"><p>Some of its files could not be deleted, and they may include private keys. Ask an administrator to delete the folder ${r.left}.</p></div>`
      : U.un === "all" ? (V.apps.length > 0 || !V.known) && h`<p>The banks and keys on this PC are deleted. Your banks' portals still list the old keys. Remove them there, under the application's Keys.</p>` : h`<p>Your banks and keys are still in ${V.home}.</p>`}
      ${r.moved > 0 && h`<p>${plural(r.moved, "file")} moved to the Recycle Bin.</p>`}${had && h`<p>The files you downloaded were not touched.</p>`}
      ${(r.stuck || []).length > 0 && h`<div class="box warn"><p>Not moved to the Recycle Bin, perhaps because a program has it open: ${r.stuck.join(", ")}</p></div>`}${reboot("uninstalling")}<div class="btns">${b("Close", "done", "p")}</div></div>`);
  },
};

const folderOf = p => p.replace(/[\\/][^\\/]*$/, "");
const denied = () => h`<div class="box warn"><p>Windows asked for permission and the answer was No. Nothing was changed.</p></div>`;
const reboot = (what = "installing") => U.result && U.result.reboot && h`<div class="box warn"><p>Restart Windows to finish ${what} Rapid Bridge.</p></div>`;
// net is the proxy and the port, as Settings and the installer ask for them.
const net = e => h`<label class="chk"><input type="checkbox" data-a="proxyOn" ${e.on ? new Html("checked") : ""}><span>My company uses a proxy server</span></label>
  ${e.on && h`<div class="fields" style="padding:12px 0 0 28px">${field("Address", "edit.host", e.host, "proxy.example.com")}${field("Port", "edit.port", e.port, "8080")}${field("User name, if it asks for one", "edit.user", e.user)}${field("Password", "edit.password", e.password, e.saved && e.user === e.saved ? "Saved" : "", "password")}</div>`}
  <div style="max-width:200px;margin:12px 0">${field("Port on this PC", "edit.bridge", e.bridge)}</div>`;
const netOf = (proxy, bridge) => {
  let p = null;
  try { p = proxy ? new URL(proxy.includes("://") ? proxy : "http://" + proxy) : null; } catch (e) { /* shown empty */ }
  const user = p ? decodeURIComponent(p.username) : "", web = p && p.protocol === "http:";
  return { on: !!p, host: p ? (web ? "" : p.protocol + "//") + p.hostname : "", port: p ? p.port || (web ? "80" : p.protocol === "https:" ? "443" : "") : "", user, saved: "", password: p ? decodeURIComponent(p.password) : "", bridge };
};

// P is how far Windows Installer is. bar is drawn once and then changed in
// place, so it moves instead of jumping.
let P = { pct: -1, action: "", permitted: false, stopping: false };
const doing = () => P.stopping ? "Cancelling, and putting everything back as it was" : !P.permitted ? "Waiting for your answer to Windows" : P.action || "Getting ready";
const bar = () => h`<div class="prog ${P.pct < 0 || P.stopping ? "wait" : ""}"><i style="width:${Math.max(P.pct, 0)}%"></i></div><p aria-live="polite" class="doing">${doing()}</p>`;
async function during(route, method, args) {
  P = { pct: -1, action: "", permitted: false, stopping: false };
  U.route = route;
  U.denied = false;
  draw();
  const t = setInterval(async () => {
    try {
      const n = await call("progress"), was = P;
      if (U.route !== route) return;
      P = n;
      if (was.permitted !== n.permitted || was.stopping !== n.stopping) return draw();
      const e = root.querySelector(".prog");
      if (!e) return;
      e.classList.toggle("wait", n.pct < 0 || n.stopping);
      e.firstChild.style.width = Math.max(n.pct, 0) + "%";
      const p = root.querySelector(".doing");
      if (p.textContent !== doing()) p.textContent = doing();
    } catch (e) { /* the answer below says what happened */ }
  }, 300);
  try { return await call(method, args); } finally { clearInterval(t); }
}
const refused = e => /the answer was No/.test(e.message);

const field = (label, key, value, hint = "", type = "text") => h`<label class="f"><span>${label}</span><input data-i="${key}" type="${type}" spellcheck="false" autocomplete="off" placeholder="${hint}" value="${value}"></label>`;

// missingApp is for a program that opened this window for an application
// that isn't here.
function missingApp(title) {
  if (!V.known) return page(h`${head(title)}${unknown("Your applications")}`, U.ret && b("Close", "done"));
  return page(h`${head(title)}<div class="box warn"><p>${U.app} isn't on this PC yet. Add it first, then upload its keys.</p>${b("Add it", "addThis", "p adm", U.app)}</div>`, U.ret && b("Close", "done"));
}

// uploads lists the person's banks that offer an application, each with its
// own link, then other banks that offer it.
function uploads(a, cap) {
  const known = !!a.offers, st = V.catalog.state, q = U.q.trim();
  const state = k => { const o = offerOf(a.offers, k.code); return !known || !listed(k.code) ? "unknown" : !o ? "no" : o.ended ? "ended" : o.new ? "new" : "yes"; };
  const mine = V.banks.map(k => ({ ...k, s: state(k) })), yes = mine.filter(k => ["unknown", "yes", "new"].includes(k.s)).sort((x, y) => (y.s === "new") - (x.s === "new") || byName(x, y)), ended = mine.filter(k => k.s === "ended").sort(byName);
  const rest = (a.offers || []).filter(o => !o.ended && !own(o.code)).map(o => listed(o.code)).filter(Boolean).sort(byName);
  const fy = yes.filter(hit), fe = ended.filter(hit), fr = rest.filter(hit);
  const cut = U.all || q || yes.length <= 8 ? fy : fy.slice(0, Math.max(cap, 6)), more = U.others || q || !yes.length ? fr : [];
  const row = k => h`<div class="row">${pic(k)}<span class="t"><b>${k.name}</b><small>${U.marks[a.slug + "|" + a.fp + "|" + k.code] || k.portal}</small></span>${k.s === "new" && h`<span class="new">New</span>`}<span class="act">${!k.hasKeys ? h`<span class="bad">Keys missing</span>${b("Get keys", "getKeys", "s adm", k.code)}` : a.links.includes(k.code) ? h`${b("Copy link", "copyLink", "s", k.code)}${b("Open upload page", "openLink", "s", k.code)}` : h`<span class="muted">No upload link</span>`}</span></div>`;
  const top = h`${a.fp && h`<div class="fpbar"><span class="muted">Fingerprint</span><span class="fp">${a.fp}</span></div>`}${!known && V.banks.length > 0 && h`<p class="muted">${st === "none" ? "The list of banks didn't load, so all your banks are listed. " : "All your banks are listed. "}Upload only where it is registered.</p>`}${search(yes.length + rest.length, known ? "Search the banks that offer it" : "Search your banks")}`;
  if (q && !fy.length && !fe.length && !fr.length) {
    const not = known && [...V.catalog.banks, ...V.banks].find(hit);
    return h`${top}<div class="list">${not ? h`<div class="row">${pic(not)}<span class="t">${not.name} doesn't offer ${a.name} yet.</span></div>` : noHit()}</div>`;
  }
  return h`${top}${fy.length > 0 && h`<div class="list">${cut.map(row)}${cut.length < fy.length && h`<div class="row slim">${link(`Show all ${yes.length}`, "all")}</div>`}</div>`}
    ${fe.length > 0 && h`<div class="list" style="margin-top:12px">${fe.map(k => h`<div class="row off">${pic(k)}<span class="t"><b>${k.name}</b><small>Stopped offering ${a.name} on ${offerOf(a.offers, k.code).ended}. Its keys are still on this PC.</small></span></div>`)}</div>`}
    ${more.length > 0 ? h`<div style="margin:18px 0 8px"><b>Not in Rapid Bridge yet</b><div class="muted" style="font-size:13px;margin-top:2px">${more.length === 1 ? "This bank offers" : "These banks offer"} ${a.name}. Add ${more.length === 1 ? "it" : "one"} to Rapid Bridge, then upload the keys.</div></div><div class="list">${more.map(k => h`<div class="row">${pic(k)}<span class="t"><b>${k.name}</b><small>${k.portal}</small></span><span class="act">${b("Add to Rapid Bridge", "addHere", "s adm", k.code)}</span></div>`)}</div>`
      : rest.length > 0 && !q && h`<div style="margin-top:12px">${link(`Show ${rest.length} more ${rest.length === 1 ? "bank that offers" : "banks that offer"} it, not in Rapid Bridge yet`, "others")}</div>`}
    ${!yes.length && !rest.length && h`<div class="box line"><p>${V.banks.length ? `None of your banks offers ${a.name} yet.` : "Add a bank first."}</p>${b("Add banks", "go", "p s", "banksAdd")}</div>`}
    ${a.fp && h`<div style="margin-top:12px">${link("Save the public keys as a file", "saveKeys", a.slug)}</div>`}`;
}

const NAV = [["home", "Home", I.home], ["banks", "Banks", I.bank], ["apps", "Applications", I.apps], ["settings", "Settings", I.gear]];
const PART = { home: "home", banks: "banks", bank: "banks", bankKeys: "banks", banksAdd: "banks", apps: "apps", app: "apps", appsAdd: "apps", upload: "apps", renew: "apps", settings: "settings", uninstall: "settings" };
// The pages that stand alone, whether or not Rapid Bridge is installed.
const ALONE = ["install", "installing", "installed", "installFail", "uninstalling", "uninstallFail", "uninstalled"];
const root = document.getElementById("app");
let drawn = "";

// A redraw between pressing a button and letting go would replace the button,
// and the click would be lost. So it waits until the button is let go.
let held = false, owed = false;
const letGo = () => { held = false; if (owed) setTimeout(() => { if (owed && !held) draw(); }); };
root.addEventListener("pointerdown", e => { held = !!e.target.closest("button,label"); });
document.addEventListener("keydown", e => { if (e.key === " " && e.target.closest("button")) held = true; });
for (const n of ["pointerup", "pointercancel", "keyup"]) document.addEventListener(n, letGo);
document.addEventListener("pointermove", e => { if (held && !e.buttons) letGo(); });
window.addEventListener("blur", letGo);

function draw() {
  owed = held;
  if (held) return;
  const f = document.activeElement, id = f && f.dataset && (f.dataset.i ? "i|" + f.dataset.i : f.dataset.a ? "a|" + f.dataset.a + "|" + f.dataset.v : ""), text = f && f.tagName === "INPUT" && /^(text|search|password)$/.test(f.type);
  const at = text ? [f.selectionStart, f.selectionEnd] : null, here = U.route + "|" + U.app + "|" + U.bank, same = here === drawn, body = root.querySelector(".body"), top = body ? body.scrollTop : 0;
  let out;
  if (!V) out = h`<div class="main bare"></div>`;
  else if (!V.installed && !ALONE.includes(U.route)) out = h`<div class="main bare">${page(h`<div class="mid"><img class="logo" src="${LOGO}" alt="Rapid">${head("Rapid Bridge is not installed on this PC")}<p>Run the Rapid Bridge installer first.</p><div class="btns">${b("Close", "done", "p")}</div></div>`)}</div>`;
  else {
    const bare = U.ret || U.guide || ALONE.includes(U.route), side = !bare && h`<nav class="side" aria-label="Rapid Bridge"><img class="logo" src="${LOGO}" alt="Rapid">${NAV.map(n => h`<button class="nav" data-a="go" data-v="${n[0]}" ${PART[U.route] === n[0] ? new Html('aria-current="page"') : ""}>${icon(n[2])}${n[1]}</button>`)}<div class="ver">Version ${V.version}</div></nav>`;
    out = h`<div class="main ${bare ? "bare" : ""}">${side}${R[U.route]()}</div>`;
  }
  const d = U.dlg && h`<div class="veil"><div class="dlg" role="alertdialog" aria-modal="true" aria-labelledby="dlgt"><h3 id="dlgt">${U.dlg.title}</h3>${U.dlg.text && h`<p style="white-space:pre-line">${U.dlg.text}</p>`}${U.dlg.detail && h`<small>${U.dlg.detail}</small>`}<div class="btns">${U.dlg.yes ? h`<button class="btn" data-a="closeDlg" data-v="">Cancel</button><button class="btn p" data-a="${U.dlg.yes[1]}" data-v="${U.dlg.yes[2]}">${U.dlg.yes[0]}</button>` : h`<button class="btn p" data-a="closeDlg" data-v="">Close</button>`}</div></div></div>`;
  root.innerHTML = put(h`${out}${d}${U.toast && h`<div class="toast" role="status">${U.toast}</div>`}`);
  if (U.dlg) root.querySelector(".main").inert = true;
  drawn = here;
  if (same && root.querySelector(".body")) root.querySelector(".body").scrollTop = top;
  if (U.dlg) return root.querySelector(".dlg .btn").focus();
  if (!same && body) { const t = root.querySelector("h3[tabindex]"); if (t) t.focus({ preventScroll: true }); return; }
  if (!id) return;
  const e = [...root.querySelectorAll("[data-i],[data-a]")].find(e => (e.dataset.i ? "i|" + e.dataset.i : "a|" + e.dataset.a + "|" + e.dataset.v) === id);
  if (e) { e.focus({ preventScroll: true }); if (at && e.setSelectionRange) e.setSelectionRange(at[0], at[1]); }
}

const waiting = {};
let last = 0;
const call = (method, args = {}) => new Promise((ok, no) => {
  const id = ++last;
  waiting[id] = [ok, no];
  SEND(JSON.stringify({ id, method, args, token: TOKEN }));
});
window.bridgeReply = (id, error, value) => { const w = waiting[id]; if (!w) return; delete waiting[id]; error ? w[1](new Error(error)) : w[0](value); };

const tell = text => { U.toast = text; draw(); clearTimeout(tell.t); tell.t = setTimeout(() => { U.toast = ""; draw(); }, 3200); };
const complain = e => {
  const [text, detail] = String(e && e.message || e).split("\n\nTechnical detail: "), [first, ...rest] = text.split(/(?<=[.?!])\s+/);
  U.dlg = { title: first, text: rest.join(" "), detail };
  draw();
};
const show = v => { if (v && v.catalog) { V = v; pictures(); } };

// pictures gets the logos this page doesn't have yet. One that can't be had
// is asked for again only when the catalog is read again.
async function pictures() {
  const want = [...new Set([...V.banks, ...V.apps, ...V.catalog.banks, ...V.catalog.clients].map(x => x.logo).filter(s => s && !(s in L)))];
  if (!want.length) return;
  want.forEach(s => { L[s] = ""; });
  try { Object.assign(L, await call("logos", { list: want })); draw(); } catch (e) { /* initials stay */ }
}
async function catalog(asked) {
  try {
    const v = await call("catalog", { on: asked });
    for (const s in L) if (!L[s]) delete L[s];
    show(v);
    prefill(true);
    draw();
  } catch (e) { if (asked) complain(e); }
}

// work runs one change at a time: every button is off until it ends.
async function work(key, fn) {
  if (U.busy) return;
  U.busy = key;
  draw();
  try { await fn(); } catch (e) { U.busy = ""; complain(e); }
  U.busy = "";
  draw();
}

const go = (route, more = {}) => {
  Object.assign(U, fresh(), { route }, more);
  if (["app", "appsAdd", "banksAdd", "upload", "apps"].includes(route)) catalog(false);
  prefill();
};
// prefill puts in the bank and the application the window was opened with.
// The bank is picked from the list, or typed in when the list doesn't have
// it, which is known only once the list is here.
let given = { bank: true, app: true };
function prefill(listIsHere) {
  const s = V.start;
  if (U.route === "banksAdd" && given.bank && s.bank && !own(s.bank) && !U.pick.length && !U.man.code && (listed(s.bank) || listIsHere)) {
    given.bank = false;
    const k = listed(s.bank);
    if (k) { U.pick = [k.code]; U.first = k.code; } else U.man = { on: true, portal: s.portal || "", code: s.bank };
  }
  if (U.route === "appsAdd" && U.guide && given.app && s.app && !theApp(s.app) && !U.sel && (client(s.app) || listIsHere)) {
    given.app = false;
    const c = client(s.app);
    if (c && c.usable) U.sel = c.slug; else { U.sel = "?"; U.slug = s.app; }
  }
}
// leave is Done and Cancel: back to the program that opened the window, or
// to the page before.
const leave = () => U.ret ? call("close") : (go(U.route === "banksAdd" ? "banks" : "app"), draw());

async function addBanks(codes, typed) {
  U.q = "";
  U.res = {};
  const jobs = codes.map(code => ({ key: code, args: { code } }));
  if (typed) jobs.push({ key: "\u0000typed", args: { code: U.man.code, portal: U.man.portal } });
  jobs.forEach((j, i) => { U.res[j.key] = { s: i ? "wait" : "busy" }; });
  let done = 0;
  await work("addBanks|", async () => {
    for (const j of jobs) {
      U.res[j.key] = { s: "busy" };
      draw();
      try {
        show(await call("addBank", j.args));
        delete U.res[j.key];
        U.pick = U.pick.filter(c => c !== j.key);
        if (j.key === "\u0000typed") U.man = { on: false, portal: "", code: "" };
        done++;
      } catch (e) {
        if (/the answer was No/.test(e.message)) { U.res = {}; throw e; }
        U.res[j.key] = { s: "fail", text: e.message.split("\n\n")[0] };
      }
    }
  });
  if (!done || U.dlg) return;
  if (!Object.keys(U.res).length && !U.ret) go(U.guide ? "appsAdd" : "banks");
  tell(done === 1 ? "The bank is added." : `${done} banks are added.`);
}
// runInstaller downloads a Rapid client's installer, runs it and waits for
// it. agreed: the person said yes to one that isn't signed.
async function runInstaller(slug, agreed) {
  const r = await call("installClient", { slug, on: agreed }), name = (theApp(slug) || client(slug) || { name: slug }).name;
  if (r.ask) {
    U.dlg = { title: `The installer for ${name} isn't signed`, text: "Windows can't confirm who made it. Rapid Bridge checked that it's the same file as in Rara Labs' list. Run it only if you meant to install it.", yes: ["Run it anyway", "runUnsigned", slug] };
    return;
  }
  show(r.state);
  tell(r.cancelled ? `${name} wasn't installed. You can install it from its page.` : r.reboot ? `${name} is installed. Restart Windows to finish.` : `${name}'s installer has finished.`);
}
async function addApp(slug, file) {
  await work("addApp|", async () => {
    show(await call("addApp", { slug }));
    let failed = null;
    const c = client(slug), runs = file && c && c.installer;
    if (runs) {
      U.busy = "addApp|install";
      draw();
      try { await runInstaller(slug, false); } catch (e) { failed = e; }
    } else if (file) {
      U.busy = "addApp|download";
      draw();
      try { show(await call("download", { slug })); } catch (e) { failed = e; }
    }
    const ask = U.dlg;
    if (U.guide && !V.banks.length) go("finish"); else go("upload", { app: slug });
    U.dlg = ask;
    // The keys are made either way, and the file can be downloaded again
    // from the application's page.
    if (failed) complain(failed); else if (file && !runs) tell("Downloaded and checked.");
  });
}

const A = {
  go(v) { go(v); }, bank(v) { go("bank", { bank: v }); }, app(v) { go("app", { app: v }); }, renew(v) { go("renew", { app: v }); },
  closeDlg() { if (U.dlg && U.dlg.yes) call("dropInstaller"); U.dlg = null; }, done() { return ALONE.includes(U.route) ? call("close") : leave(); }, allTodo() { U.allTodo = true; }, all() { U.all = true; }, others() { U.others = true; }, sel(v) { U.sel = v; }, man() { U.man.on = !U.man.on; },
  pick(v) { U.pick = U.pick.includes(v) ? U.pick.filter(c => c !== v) : [...U.pick, v]; delete U.res[v]; },
  power() { return V.service === "running" ? A.stop() : A.start(); },
  start() { return began("start", "start"); },
  usePort() { return began("usePort", "usePort"); },
  stop() { V.service = "stopping"; return work("power|", async () => { try { show(await call("stop")); } catch (e) { show(await call("state")); throw e; } }); },
  reload() { return work("reload|", () => catalog(true)); },
  getKeys(v) { return work("getKeys|" + v, async () => { show(await call("getBankKeys", { code: v })); tell(`Received ${own(v).name}'s keys.`); }); },
  checkKeys(v) {
    return work("checkKeys|" + v, async () => {
      const r = await call("checkBankKeys", { code: v });
      if (r.same) return tell("The bank still uses these keys.");
      U.route = "bankKeys";
      U.newKeys = r.fp;
    });
  },
  useKeys(v) { return work("useKeys|" + v, async () => { show(await call("useBankKeys", { code: v, fp: U.newKeys })); U.newKeys = null; tell("Rapid Bridge now uses the new keys."); }); },
  copyBank(v) { return work("copyBank|" + v, async () => { await call("copyBankKeys", { code: U.bank, what: v }); tell(v === "both" ? "Copied both keys and the fingerprint." : `Copied the ${v === "rsa" ? "RSA" : "Ed25519"} key.`); }); },
  addBanks() { return addBanks(U.pick.slice(), U.man.portal.trim() !== "" && U.man.code.trim() !== ""); },
  tryBank(v) { return addBanks([v], false); },
  addHere(v) { return work("addHere|" + v, async () => { show(await call("addBank", { code: v })); tell(`${own(v).name} is added.`); }); },
  addApp() { return addApp(U.sel === "?" ? U.slug.trim() : U.sel, U.sel !== "?"); },
  addThis(v) { return addApp(v, false); },
  copyLink(v) { return work("copyLink|" + v, async () => { await call("copyLink", { slug: U.app, code: v }); mark(v, "Link copied"); }); },
  openLink(v) { return work("openLink|" + v, async () => { await call("openLink", { slug: U.app, code: v }); mark(v, "Upload page opened"); }); },
  saveKeys(v) { return work("saveKeys|" + v, async () => { tell("Saved as " + await call("saveKeys", { slug: v })); }); },
  makeNew(v) { return work("makeNew|" + v, async () => { show(await call("renew", { slug: v, days: Number(U.days) })); go("upload", { app: v }); tell("The new keys are made. Upload them to each bank."); }); },
  download(v) { return work("download|" + v, async () => { show(await call("download", { slug: v })); tell("Downloaded and checked."); }); },
  runInstaller(v) { return work("runInstaller|" + v, () => runInstaller(v, false)); },
  runUnsigned(v) { U.dlg = null; return work("runInstaller|" + v, () => runInstaller(v, true)); },
  showFile(v) { return work("showFile|" + v, () => call("showFile", { slug: v })); },
  info(v) { return work("info|" + v, () => call("info", { slug: v })); },
  folder() { return work("folder|", async () => show(await call("folder"))); },
  log() { return work("log|", () => call("log")); },
  icon() { return work("icon|", async () => { try { show(await call("icon", { on: !V.icon })); } catch (e) { show(await call("state")); throw e; } }); },
  startWin() { return work("startWin|", async () => show(await call("startWin", { on: !V.startWin }))); },
  edit() {
    if (U.edit) { U.edit = null; return; }
    U.edit = netOf(V.proxy, V.port);
    U.edit.saved = U.edit.user;
  },
  proxyOn() { U.edit.on = !U.edit.on; },
  upload(v) { go("upload", { app: v }); },
  startOn() { U.start = !U.start; },
  net() { U.net = !U.net; if (U.net && !U.edit) U.edit = netOf(V.setup.proxy, V.setup.port); },
  async install() {
    const mode = V.setup.mode, e = U.edit || netOf(V.setup.proxy, V.setup.port);
    try {
      const r = await during("installing", "install", { on: U.start, port: e.bridge, proxy: { on: e.on, host: e.host, port: e.port, user: e.user, password: e.password } });
      if (r.state) show(r.state);
      U.result = r;
      if (r.cancelled) { U.route = "install"; tell("Cancelled. Everything is as it was."); } else if (!r.ok) U.route = "installFail";
      else if (mode !== "new") U.route = "installed";
      else { U.guide = true; go("banksAdd"); catalog(true); }
    } catch (x) {
      U.route = "install";
      if (refused(x)) U.denied = true; else { if (/port/.test(x.message)) { U.net = true; U.edit = e; } return complain(x); }
    }
    draw();
  },
  cancelInstall() { P.stopping = true; call("cancelInstall"); },
  setupLog() { return work("setupLog|", () => call("setupLog")); },
  // The installer's own copy of this window gives way to the installed one.
  openApp() {
    if (V.setup && V.setup.mode === "guide") { U.guide = false; return go("home"); }
    return work("openApp|", async () => { await call("openApp"); await call("close"); });
  },
  startOpen() {
    return work("startOpen|", async () => {
      const r = await call("start");
      if (r.failed) throw new Error(`Rapid Bridge could not start. ${r.failed === "port" ? `Another program is using port ${V.port}, which it needs. Choose another port in Settings.` : "Its log says why: open it in Settings."}` + (r.detail ? "\n\nTechnical detail: " + r.detail : ""));
      show(r);
      if (V.setup.mode === "guide") { U.guide = false; go("home"); return; }
      await call("openApp");
      await call("close");
    });
  },
  un(v) { U.un = v; }, file(v) { U.files = U.files.includes(v) ? U.files.filter(x => x !== v) : [...U.files, v]; },
  async uninstall() {
    try {
      const r = await during("uninstalling", "uninstall", { keep: U.un === "keep", list: U.files });
      if (r.closing) return call("close");
      U.result = r;
      U.route = r.ok ? "uninstalled" : "uninstallFail";
    } catch (x) {
      U.route = "uninstall";
      if (refused(x)) U.denied = true; else return complain(x);
    }
    draw();
  },
  saveNet() { const e = U.edit; return work("saveNet|", async () => { show(await call("configure", { port: e.bridge, proxy: { on: e.on, host: e.host, port: e.port, user: e.user, password: e.password } })); U.edit = null; tell("Saved."); }); },
};
const mark = (code, text) => { const a = theApp(U.app); U.marks[a.slug + "|" + a.fp + "|" + code] = text; };
function began(key, method) {
  U.failed = null;
  if (method === "start") V.service = "starting";
  return work(key + "|", async () => {
    try {
      const r = await call(method);
      if (r.failed) { U.failed = r; if (U.route !== "home") go("home"); show(await call("state")); } else show(r);
    } catch (e) { show(await call("state")); throw e; }
  });
}

root.addEventListener("click", e => {
  const t = e.target.closest("button[data-a]");
  if (!t || t.disabled) return;
  A[t.dataset.a](t.dataset.v);
  draw();
});
root.addEventListener("change", e => {
  const t = e.target;
  if (t.dataset.a) { A[t.dataset.a](t.dataset.v); draw(); } else if (t.tagName === "SELECT") U[t.dataset.i] = t.value;
});
root.addEventListener("input", e => {
  const k = e.target.dataset.i;
  if (!k || e.target.tagName === "SELECT") return;
  const [x, y] = k.split(".");
  if (y) U[x][y] = e.target.value; else U[x] = e.target.value;
  draw();
});
document.addEventListener("keydown", e => {
  if (e.key === "Escape" && U.dlg) { A.closeDlg(); draw(); }
  if (e.key === "Enter" && e.target.tagName === "INPUT" && /^(text|password)$/.test(e.target.type)) { const p = root.querySelector(".foot .btn.p:not(:disabled)") || (U.edit && root.querySelector('[data-a="saveNet"]:not(:disabled)')); if (p) p.click(); }
});
// Nothing may be dropped on the page or navigate it away.
for (const n of ["dragover", "drop", "contextmenu"]) document.addEventListener(n, e => { if (n !== "contextmenu" || !e.target.closest("input,code,dd,.fp")) e.preventDefault(); });

// The bridge can be started, stopped or changed by other programs too.
let read = 0;
async function look() {
  if (U.busy || document.hidden || !V || !V.installed || ALONE.includes(U.route)) return;
  const s = await call("service");
  if (U.busy || ALONE.includes(U.route) || s === V.service) return;
  if (s === "running") U.failed = null;
  show(await call("state"));
  draw();
}
setInterval(() => look().catch(() => {}), 3000);
window.addEventListener("focus", async () => {
  if (U.busy || !V || ALONE.includes(U.route) || Date.now() - read < 10000) return;
  read = Date.now();
  try { const v = await call("state"); if (!U.busy && !ALONE.includes(U.route)) { show(v); draw(); } } catch (e) { /* the next look tries again */ }
});

draw();
call("state").then(v => {
  read = Date.now();
  const s = v.start;
  show(v);
  Object.assign(U, { route: s.route, app: s.app || "", bank: "", ret: !!s.return });
  const w = v.setup;
  if (w) {
    U.start = w.start;
    U.guide = w.mode === "guide";
    if (w.go) { // the choices were made in the window this one took over from
      U.un = w.keep ? "keep" : "all";
      U.files = w.files || [];
      return A.uninstall();
    }
  }
  prefill();
  if (s.start && V.service === "stopped") A.start(); // "See why it couldn't start" at the icon
  draw();
  catalog(false);
}, complain);
})();
