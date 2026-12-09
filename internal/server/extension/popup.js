// seekr capture: sends the page in the current tab, as the browser shows it,
// to seekr as evidence, and lists the pages seekr's AI asked you to visit.
"use strict";
const ext = typeof browser !== "undefined" ? browser : chrome;
const $ = (id) => document.getElementById(id);
let cfg = { server: "", token: "" };
let person = null; // { id, name }
let visitId = "";
let tab = null;

function show(id, on) { $(id).hidden = !on; }
function msg(id, text, kind) { const el = $(id); el.textContent = text; el.className = "msg " + (kind || ""); }

// Same rule as seekr's server: scheme, www., m. and a trailing slash do not matter.
function sameURL(raw) {
  try {
    const u = new URL(raw);
    let host = u.hostname.toLowerCase().replace(/^www\./, "").replace(/^m\./, "");
    if (host === "twitter.com") host = "x.com";
    return host + u.pathname.replace(/\/$/, "").toLowerCase() + (u.search ? u.search : "");
  } catch { return raw.toLowerCase(); }
}

async function api(path, opts = {}) {
  const res = await fetch(cfg.server + "/api" + path, {
    ...opts,
    headers: { "Authorization": "Bearer " + cfg.token, "Content-Type": "application/json", "X-Seekr": "extension", ...(opts.headers || {}) },
  });
  const text = await res.text();
  let body = null;
  try { body = text ? JSON.parse(text) : null; } catch { body = null; }
  if (!res.ok) throw new Error((body && body.error) || res.status + " " + res.statusText);
  return body;
}

function el(tag, props = {}, ...children) {
  const e = document.createElement(tag);
  Object.assign(e, props);
  for (const c of children) e.append(c);
  return e;
}

function choosePerson(p) {
  person = p;
  $("person-results").replaceChildren();
  $("person-search").value = "";
  show("person-chosen", !!p);
  if (p) {
    const change = el("button", { className: "link", textContent: "Change" });
    change.onclick = () => choosePerson(null);
    $("person-chosen").replaceChildren(el("span", { textContent: p.name }), change);
    ext.storage.local.set({ lastPerson: p });
  }
}

let searchTimer = 0;
async function searchPeople() {
  const q = $("person-search").value.trim();
  if (!q) { $("person-results").replaceChildren(); return; }
  try {
    const people = await api("/people?q=" + encodeURIComponent(q));
    $("person-results").replaceChildren(...(people || []).slice(0, 6).map((p) => {
      const item = el("div", { className: "item", textContent: p.name });
      item.onclick = () => choosePerson({ id: p.id, name: p.name });
      return item;
    }));
  } catch (e) { msg("capture-msg", e.message, "error"); }
}

async function loadVisits() {
  let visits = [];
  try { visits = await api("/visits?status=pending"); } catch (e) { msg("capture-msg", e.message, "error"); return; }
  $("pending-count").textContent = visits.length ? "(" + visits.length + ")" : "";
  const here = tab && visits.find((v) => sameURL(v.url) === sameURL(tab.url));
  if (here) {
    visitId = here.id;
    $("requested").replaceChildren(el("strong", { textContent: "Requested for " + (here.person_name || "a person") }),
      el("div", { textContent: here.reason || "" }));
    show("requested", true);
    if (here.person_id) choosePerson({ id: here.person_id, name: here.person_name });
  }
  $("pending").replaceChildren(...(visits.length ? visits.map((v) => {
    const open = el("button", { textContent: "Open" });
    open.onclick = () => ext.tabs.create({ url: v.url });
    const dismiss = el("button", { textContent: "Dismiss" });
    dismiss.onclick = async () => { await api("/visits/" + v.id, { method: "PUT", body: JSON.stringify({ status: "dismissed" }) }); loadVisits(); };
    return el("div", { className: "item" },
      el("div", { textContent: (v.person_name || "") + (v.reason ? ": " + v.reason : "") }),
      el("div", { className: "url", textContent: v.url }),
      el("div", { className: "row" }, open, dismiss));
  }) : [el("p", { className: "muted", textContent: "Nothing requested right now." })]));
}

async function capture() {
  if (!tab || !/^https?:/.test(tab.url || "")) { msg("capture-msg", "Only web pages can be captured.", "error"); return; }
  if (!person && !visitId) { msg("capture-msg", "Choose the person this page is about.", "error"); return; }
  $("capture").disabled = true;
  msg("capture-msg", "Capturing…");
  try {
    const [res] = await ext.scripting.executeScript({
      target: { tabId: tab.id },
      func: () => ({ html: "<!DOCTYPE html>\n" + document.documentElement.outerHTML, title: document.title, url: location.href }),
    });
    const page = res.result;
    let screenshot = "";
    try { screenshot = await ext.tabs.captureVisibleTab(tab.windowId, { format: "png" }); } catch { /* some pages refuse */ }
    const out = await api("/evidence/browser", {
      method: "POST",
      body: JSON.stringify({ url: page.url, title: page.title, html: page.html, screenshot, person_id: person ? person.id : "", visit_id: visitId, note: $("note").value }),
    });
    const n = out.visits_completed;
    msg("capture-msg", "Saved" + (person ? " to " + person.name : "") + (n ? ". " + n + " request" + (n > 1 ? "s" : "") + " answered." : "."), "ok");
    $("note").value = "";
    show("requested", false);
    visitId = "";
    loadVisits();
  } catch (e) {
    msg("capture-msg", e.message, "error");
  } finally {
    $("capture").disabled = false;
  }
}

async function connect() {
  let server = $("server").value.trim().replace(/\/+$/, "");
  const token = $("token").value.trim();
  if (!/^https?:\/\//.test(server)) server = "http://" + server;
  let origin;
  try { origin = new URL(server).origin; } catch { msg("setup-msg", "Enter the address of your seekr server.", "error"); return; }
  // The extension may only talk to the seekr server you name here.
  const granted = await ext.permissions.request({ origins: [origin + "/*"] });
  if (!granted) { msg("setup-msg", "seekr needs permission to reach " + origin + ".", "error"); return; }
  cfg = { server: origin, token };
  try {
    await api("/visits?status=pending");
  } catch (e) {
    msg("setup-msg", "Could not connect: " + e.message, "error");
    return;
  }
  await ext.storage.local.set({ server: origin, token });
  start();
}

async function start() {
  const st = await ext.storage.local.get(["server", "token", "lastPerson"]);
  cfg = { server: st.server || "", token: st.token || "" };
  if (!cfg.server || !cfg.token) {
    show("setup", true); show("main", false); show("settings-btn", false);
    $("server").value = cfg.server;
    return;
  }
  show("setup", false); show("main", true); show("settings-btn", true);
  [tab] = await ext.tabs.query({ active: true, currentWindow: true });
  if (st.lastPerson) choosePerson(st.lastPerson);
  loadVisits();
}

$("save").onclick = connect;
$("capture").onclick = capture;
$("settings-btn").onclick = () => { show("setup", true); show("main", false); $("server").value = cfg.server; };
$("person-search").oninput = () => { clearTimeout(searchTimer); searchTimer = setTimeout(searchPeople, 250); };
start();
