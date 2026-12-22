"use strict";
// eGNnet single-page app (vanilla JS, no build step).

const state = {
  lang: "en",
  i18n: {},
  lookups: {},
  me: null,
  myDivisions: [],
  activeDivision: null, // id of the GN division the officer is working in (workspace)
  view: { name: "dashboard" },
};

const root = document.getElementById("root");

// ---------- helpers ----------
function t(k) { return state.i18n[k] || k; }
function esc(s) { return (s == null ? "" : String(s)).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c])); }

async function api(method, path, body) {
  const opt = { method, headers: {} };
  if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
  const res = await fetch(path, opt);
  let data = null;
  try { data = await res.json(); } catch (e) {}
  if (!res.ok) throw Object.assign(new Error((data && data.error) || res.statusText), { status: res.status, data });
  return data;
}

function toast(msg) {
  const el = document.getElementById("toast");
  el.textContent = msg; el.classList.add("show");
  setTimeout(() => el.classList.remove("show"), 1800);
}

async function setLanguage(lang) {
  state.lang = lang;
  state.i18n = await fetch("/api/i18n/" + lang).then(r => r.json()).catch(() => ({}));
  try { state.lookups = await api("GET", "/api/lookups?lang=" + lang); } catch (e) { state.lookups = {}; }
}

function options(category, selected, withBlank) {
  const list = state.lookups[category] || [];
  let html = withBlank ? `<option value="">${esc(t("none_selected"))}</option>` : "";
  for (const o of list) {
    if (o.retired && o.code !== selected) continue; // retired: only kept for records that already use it
    html += `<option value="${esc(o.code)}" ${o.code === selected ? "selected" : ""}>${esc(o.name)}</option>`;
  }
  return html;
}
function lookupName(category, code) {
  const o = (state.lookups[category] || []).find(x => x.code === code);
  return o ? o.name : (code || "");
}

// ---------- boot ----------
async function boot() {
  const cfg = await api("GET", "/api/config").catch(() => ({ setup_complete: false, default_language: "en" }));
  await setLanguage(cfg.default_language || "en");
  if (!cfg.setup_complete) return renderSetup();
  try {
    await enterApp();
  } catch (e) {
    renderLogin();
  }
}

// enterApp loads the session context, resolves the working division, and shows
// either the workspace picker (officer assigned to several divisions, none
// chosen yet) or the app scoped to the active division.
async function enterApp() {
  state.me = await api("GET", "/api/me");
  if (state.me.language) await setLanguage(state.me.language);
  state.myDivisions = await api("GET", "/api/my-divisions");
  let act = state.me.active_division || "";
  if (!act && state.myDivisions.length === 1) {
    act = state.myDivisions[0].id;
    await api("POST", "/api/active-division", { gn_division_id: act }).catch(() => {});
  }
  if (act && !state.myDivisions.some(d => d.id === act)) act = ""; // stale
  state.activeDivision = act || null;
  if (!state.activeDivision) return renderWorkspacePicker();
  state.view = { name: "dashboard" };
  renderApp();
}

// the active division's display object / label
function activeDiv() { return state.myDivisions.find(d => d.id === state.activeDivision) || null; }
function dsLabel(d) { return (d && (d["ds_name_" + state.lang] || d.ds_name)) || ""; }
// "645 · Thalkotuwa": the traditional GN number officers use (gn_no), not the
// MOHA LIFe code (gn_code, e.g. 2-1-12-200), which stays an internal reference.
function gnPrefix(d) { return d && d.gn_no ? d.gn_no + " · " : ""; }
function divLabel(d) { return d ? gnPrefix(d) + (d["name_" + state.lang] || d.name_en) : ""; }

async function setActiveDivision(id) {
  await api("POST", "/api/active-division", { gn_division_id: id });
  state.activeDivision = id;
  state.view = { name: "dashboard" };
  renderApp();
}

// Workspace picker: shown when the officer handles several divisions and none
// is active yet, and reachable from the top-bar switcher.
function renderWorkspacePicker() {
  root.innerHTML = `
  <div class="center-wrap"><div class="panel">
    <h1>${esc(t("choose_workspace"))}</h1>
    <p class="sub">${esc(t("choose_workspace_help"))}</p>
    <div class="ws-list">
      ${state.myDivisions.map(d => `<button class="ws-item ${d.id === state.activeDivision ? "active" : ""}" data-id="${esc(d.id)}">
        <span class="ws-code">${esc(d.gn_no || "")}</span>
        <span class="ws-name">${esc(d["name_" + state.lang] || d.name_en)}</span>
        <small>${esc(dsLabel(d))}</small></button>`).join("")}
    </div>
    <div class="row-actions">
      <button class="btn sec sm" id="ws_add">+ ${esc(t("add_division"))}</button>
      <span class="spacer"></span>
      ${state.activeDivision ? `<button class="btn sec sm" id="ws_back">${esc(t("cancel"))}</button>` : ""}
      <button class="btn sec sm" id="ws_logout">${esc(t("logout"))}</button></div>
  </div></div>`;
  root.querySelector("#ws_add").onclick = () => addDivisionModal();
  const back = root.querySelector("#ws_back");
  if (back) back.onclick = () => renderApp();
  root.querySelectorAll(".ws-item").forEach(b => b.onclick = async () => {
    try { await setActiveDivision(b.dataset.id); } catch (e) { toast(e.message); }
  });
  root.querySelector("#ws_logout").onclick = async () => { await api("POST", "/api/logout"); location.reload(); };
}

// ---------- division cascade (province → district → DS → GN) ----------
// Shared by the setup wizard and the "Add division" dialog. `p` is the id
// prefix for the four selects (e.g. "s" → #s_prov, #s_dist, #s_ds, #s_gn).
function divisionCascadeHTML(p) {
  return `<div class="grid g4">
      <div class="field"><label>${esc(t("province"))}</label><select id="${p}_prov"></select></div>
      <div class="field"><label>${esc(t("district"))}</label><select id="${p}_dist"></select></div>
      <div class="field"><label>${esc(t("ds_division"))}</label><select id="${p}_ds"></select></div>
      <div class="field"><label>${esc(t("gn_division"))}</label><select id="${p}_gn"></select></div>
    </div>`;
}
// wires the cascade inside `scope` and returns the GN <select>
function wireDivisionCascade(scope, p) {
  const prov = scope.querySelector(`#${p}_prov`), dist = scope.querySelector(`#${p}_dist`),
        ds = scope.querySelector(`#${p}_ds`), gn = scope.querySelector(`#${p}_gn`);
  const nameOf = o => o["name_" + state.lang] || o.name_en;
  // provinces, districts and DS divisions are listed in the alphabetical order
  // of the language shown (the server sorts by English name); GN divisions
  // keep their GN-number order
  const byName = rows => rows.slice().sort((a, b) => nameOf(a).localeCompare(nameOf(b), state.lang));
  const fill = (sel, rows, ph, labelFn) => { sel.innerHTML = `<option value="">${esc(ph)}</option>` +
    rows.map(r => `<option value="${esc(r.id)}">${esc(labelFn(r))}</option>`).join(""); };
  api("GET", "/api/provinces").then(rows => fill(prov, byName(rows), t("province"), nameOf));
  prov.onchange = async () => { dist.innerHTML = ds.innerHTML = gn.innerHTML = "";
    if (prov.value) fill(dist, byName(await api("GET", "/api/districts?province=" + prov.value)), t("district"), nameOf); };
  dist.onchange = async () => { ds.innerHTML = gn.innerHTML = "";
    if (dist.value) fill(ds, byName(await api("GET", "/api/ds-divisions?district=" + dist.value)), t("ds_division"), nameOf); };
  ds.onchange = async () => { gn.innerHTML = "";
    if (ds.value) fill(gn, await api("GET", "/api/gn-divisions?ds=" + ds.value), t("gn_division"), r => gnPrefix(r) + nameOf(r)); };
  return gn;
}

// ---------- setup wizard ----------
function renderSetup() {
  root.innerHTML = `
  <div class="center-wrap"><div class="panel wide">
    <h1>${esc(t("setup_title"))}</h1>
    <p class="sub">${esc(t("setup_intro"))}</p>
    <div class="restore-banner"><div><strong>${esc(t("restore_setup_title"))}</strong><br><span class="muted">${esc(t("restore_setup_banner"))}</span></div>
      <button class="btn sec" id="s_restore">${esc(t("restore_backup"))}</button></div>
    <div id="setupErr"></div>
    <h3 style="color:var(--accent)">${esc(t("officer_details"))}</h3>
    <div class="grid g2">
      <div class="field"><label>${esc(t("officer_name"))} *</label><input id="s_officer"></div>
      <div class="field"><label>${esc(t("nic"))}</label><input id="s_nic"></div>
      <div class="field"><label>${esc(t("contact"))}</label><input id="s_contact"></div>
      <div class="field"><label>${esc(t("email"))}</label><input id="s_email"></div>
      <div class="field"><label>${esc(t("office_name"))}</label><input id="s_office"></div>
      <div class="field"><label>${esc(t("language"))}</label>
        <select id="s_lang"><option value="en">English</option><option value="si">සිංහල</option><option value="ta">தமிழ்</option></select></div>
    </div>
    <h3 style="color:var(--accent)">${esc(t("select_divisions"))}</h3>
    <p class="muted">${esc(t("select_divisions_help"))}</p>
    ${divisionCascadeHTML("s")}
    <button class="btn sec sm" id="s_add">+ ${esc(t("add_division"))}</button>
    <div class="chips" id="s_chips"></div>
    <h3 style="color:var(--accent)">${esc(t("login_credentials"))}</h3>
    <div class="grid g2">
      <div class="field"><label>${esc(t("username"))} *</label><input id="s_user" autocomplete="username"></div>
      <div class="field"><label>${esc(t("password"))} *</label><input id="s_pass" type="password" autocomplete="new-password"></div>
    </div>
    <div class="row-actions"><button class="btn" id="s_finish">${esc(t("finish_setup"))}</button></div>
  </div></div>`;

  root.querySelector("#s_restore").onclick = () => restoreModal(false);
  const chosen = []; // {id,label}
  const gn = wireDivisionCascade(root, "s");

  const renderChips = () => {
    root.querySelector("#s_chips").innerHTML = chosen.map((c, i) =>
      `<span class="chip">${esc(c.label)}<button data-i="${i}">×</button></span>`).join("");
    root.querySelectorAll("#s_chips .chip button").forEach(b => b.onclick = () => { chosen.splice(+b.dataset.i, 1); renderChips(); });
  };
  const showSetupErr = msg => {
    root.querySelector("#setupErr").innerHTML = `<div class="err">${esc(msg)}</div>`;
    root.querySelector("#setupErr").scrollIntoView({ behavior: "smooth", block: "center" });
  };
  // adds the currently selected GN division to the list (deduped); true if one was selected
  const addSelected = () => {
    if (!gn.value) return false;
    if (!chosen.some(c => c.id === gn.value)) {
      chosen.push({ id: gn.value, label: gn.options[gn.selectedIndex].text });
      renderChips();
    }
    return true;
  };
  // a cascade the user started but did not finish down to the GN division
  const selectionPartial = () => !gn.value && ["#s_prov", "#s_dist", "#s_ds"].some(sel => val(sel));
  root.querySelector("#s_add").onclick = () => {
    root.querySelector("#setupErr").innerHTML = "";
    if (!addSelected()) showSetupErr(t("setup_select_gn_first"));
  };
  root.querySelector("#s_finish").onclick = async () => {
    root.querySelector("#setupErr").innerHTML = "";
    // A fully filled selection counts as a division even if "Add division"
    // wasn't pressed; "Add division" is only needed for a second one.
    if (selectionPartial()) return showSetupErr(t(chosen.length ? "setup_division_incomplete_extra" : "setup_division_incomplete"));
    addSelected();
    if (!chosen.length) return showSetupErr(t("setup_division_required"));
    const payload = {
      officer_name: val("#s_officer"), nic: val("#s_nic"), contact: val("#s_contact"), email: val("#s_email"),
      office_name: val("#s_office"), language: val("#s_lang"), division_ids: chosen.map(c => c.id),
      username: val("#s_user"), password: val("#s_pass"),
    };
    try {
      await api("POST", "/api/setup", payload);
      await setLanguage(payload.language || "en");
      renderLogin();
    } catch (e) {
      showSetupErr(e.message);
    }
  };
}
function val(sel) { const e = root.querySelector(sel); return e ? e.value.trim() : ""; }

// ---------- login ----------
function renderLogin() {
  root.innerHTML = `
  <div class="center-wrap"><div class="panel">
    <h1>${esc(t("login_title"))}</h1>
    <p class="sub">${esc(t("app_title"))}</p>
    <div id="loginErr"></div>
    <div class="field"><label>${esc(t("username"))}</label><input id="l_user" autocomplete="username"></div>
    <div class="field"><label>${esc(t("password"))}</label><input id="l_pass" type="password" autocomplete="current-password"></div>
    <div class="row-actions"><a href="#" class="muted" id="l_forgot" style="margin-right:auto;align-self:center">${esc(t("forgot_password"))}</a>
      <button class="btn" id="l_go">${esc(t("login"))}</button></div>
  </div></div>`;
  root.querySelector("#l_forgot").onclick = e => { e.preventDefault(); passwordResetModal(); };
  const go = async () => {
    try {
      await api("POST", "/api/login", { username: val("#l_user"), password: val("#l_pass") });
      await enterApp();
    } catch (e) {
      root.querySelector("#loginErr").innerHTML = `<div class="err">${esc(t("bad_login"))}</div>`;
    }
  };
  root.querySelector("#l_go").onclick = go;
  root.querySelector("#l_pass").addEventListener("keydown", e => { if (e.key === "Enter") go(); });
}

// ---------- app shell ----------
function renderApp() {
  const nav = [["dashboard", t("dashboard")], ["households", t("households")], ["inventory", t("inventory")], ["diary", t("diary")], ["transfers", t("transfers")], ["exits", t("exits")], ["documents", t("document_reports")], ["settings", t("settings")]];
  root.innerHTML = `
  <header class="app-header"><div class="row">
    <div class="brand">${esc(t("app_short"))}<small>${esc(state.me.officer_name || t("app_title"))}</small></div>
    <nav class="main">${nav.map(([k, l]) => `<a href="#" data-nav="${k}" class="${state.view.name === k ? "active" : ""}">${esc(l)}</a>`).join("")}</nav>
    <div class="spacer"></div>
    <div class="header-tools">
      <button class="ws-chip switchable" id="wsSwitch" title="${esc(t("switch_division"))}">
        <span class="ws-chip-label">${esc(t("division"))}</span>
        <span class="ws-chip-val">${esc(divLabel(activeDiv()))}</span> <span class="ws-chip-caret">▾</span></button>
      <select id="langSel" title="${esc(t("language"))}">
        <option value="en" ${state.lang === "en" ? "selected" : ""}>EN</option>
        <option value="si" ${state.lang === "si" ? "selected" : ""}>සි</option>
        <option value="ta" ${state.lang === "ta" ? "selected" : ""}>த</option>
      </select>
      <span class="who">${esc(state.me.username)}</span>
      <div class="menu" id="helpMenu">
        <button class="btn sec sm" id="helpBtn" aria-haspopup="true" aria-expanded="false">? ${esc(t("help"))} ▾</button>
        <div class="menu-list" role="menu" hidden>
          <a role="menuitem" href="/help/user-guide?lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("help_user_guide"))}${state.lang === "ta" ? ` <small>(${esc(t("help_english_only"))})</small>` : ""}</a>
        </div>
      </div>
      <button class="btn sec sm" id="reportIssue" title="${esc(t("report_issue"))}">⚑ ${esc(t("report_issue"))}</button>
      <button class="btn sec sm" id="logout">${esc(t("logout"))}</button>
    </div>
  </div></header>
  <div id="updateBanner"></div>
  <div id="keyBanner"></div>
  <main id="view"></main>`;

  root.querySelectorAll("[data-nav]").forEach(a => a.onclick = e => { e.preventDefault(); state.view = { name: a.dataset.nav }; renderCurrent(); });
  root.querySelector("#reportIssue").onclick = () => issueModal();
  wireHelpMenu();
  const wsBtn = root.querySelector("#wsSwitch");
  if (wsBtn) wsBtn.onclick = () => renderWorkspacePicker();
  root.querySelector("#logout").onclick = async () => { await api("POST", "/api/logout"); location.reload(); };
  root.querySelector("#langSel").onchange = async e => {
    await setLanguage(e.target.value);
    renderApp();
  };
  renderCurrent();
  renderKeyBanner();
  if (upd.status) renderUpdateBanner();
  if (!upd.timer) pollUpdate();
}

// Help menu in the top bar: a small drop-down that closes on a pick, a click
// elsewhere or Escape.
function wireHelpMenu() {
  const menu = root.querySelector("#helpMenu");
  if (!menu) return;
  const btn = menu.querySelector("#helpBtn"), list = menu.querySelector(".menu-list");
  const close = () => { list.hidden = true; btn.setAttribute("aria-expanded", "false"); };
  btn.onclick = e => {
    e.stopPropagation();
    list.hidden = !list.hidden;
    btn.setAttribute("aria-expanded", String(!list.hidden));
  };
  list.querySelectorAll("a").forEach(a => a.addEventListener("click", close));
  if (!wireHelpMenu.bound) {
    wireHelpMenu.bound = true;
    document.addEventListener("click", e => {
      const m = document.getElementById("helpMenu");
      if (m && !m.contains(e.target)) { const l = m.querySelector(".menu-list"); l.hidden = true; m.querySelector("#helpBtn").setAttribute("aria-expanded", "false"); }
    });
    document.addEventListener("keydown", e => {
      const m = document.getElementById("helpMenu");
      if (e.key === "Escape" && m) { m.querySelector(".menu-list").hidden = true; m.querySelector("#helpBtn").setAttribute("aria-expanded", "false"); }
    });
  }
}

function setActiveNav() {
  root.querySelectorAll("[data-nav]").forEach(a => a.classList.toggle("active", a.dataset.nav === (state.view.name === "household" ? "households" : state.view.name)));
}

function renderCurrent() {
  setActiveNav();
  if (upd.status) renderUpdateBanner(); // Settings shows it even after "Later"
  if (state.view.name === "dashboard") return renderDashboard();
  if (state.view.name === "households") return renderHouseholds();
  if (state.view.name === "household") return renderHousehold(state.view.id);
  if (state.view.name === "inventory") return renderInventory();
  if (state.view.name === "diary") return renderDiary();
  if (state.view.name === "transfers") return renderTransfers();
  if (state.view.name === "exits") return renderExits();
  if (state.view.name === "documents") return renderDocuments();
  if (state.view.name === "settings") return renderSettings();
}

// ---------- dashboard ----------
async function renderDashboard() {
  const view = document.getElementById("view");
  const stats = await api("GET", "/api/stats").catch(() => ({ households: 0, members: 0 }));
  const d = activeDiv();
  view.innerHTML = `
    <div class="ws-banner">
      <div class="ws-banner-main">
        <span class="ws-banner-label">${esc(t("current_division"))}</span>
        <span class="ws-banner-name">${esc(divLabel(d))}</span>
        ${dsLabel(d) ? `<small>${esc(dsLabel(d))}</small>` : ""}
      </div>
      <div class="ws-banner-actions">
        ${d ? `<a class="btn sec sm" href="/report/division/${esc(state.activeDivision)}?lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("print_division_summary"))}</a>` : ""}
        ${state.myDivisions.length > 1 ? `<button class="btn sec sm" id="db_switch">${esc(t("switch_division"))}</button>` : ""}
      </div>
    </div>
    <div class="grid g2">
      <div class="stat"><div class="n">${stats.households}</div><div class="l">${esc(t("households"))}</div></div>
      <div class="stat"><div class="n">${stats.members}</div><div class="l">${esc(t("members"))}</div></div>
    </div>`;
  const sw = view.querySelector("#db_switch");
  if (sw) sw.onclick = () => renderWorkspacePicker();
}

// ---------- households list + criteria filter ----------
// The list is driven by a filter spec (target households|people, quick search,
// criteria). The server builds SQL from a fixed field registry and scopes every
// query to the active GN division; the same spec drives the CSV / PDF exports.
const filterState = { target: "households", match: "all", q: "", criteria: [] };
let filterMeta = null; // { fields, villages, programs }

async function loadFilterMeta() {
  const [meta, progs] = await Promise.all([
    api("GET", "/api/filter/fields"),
    api("GET", "/api/welfare-programs").catch(() => []),
  ]);
  meta.programs = (progs || []).map(p => ({ code: p.id, name: p["name_" + state.lang] || p.name_en }));
  filterMeta = meta;
}
function filterField(key) { return (filterMeta.fields || []).find(f => f.key === key); }
function fieldOptions(f) { return f.category === "welfare_program" ? filterMeta.programs : (state.lookups[f.category] || []); }
function opLabel(f, op) {
  if (f.kind === "set") return t(op === "in" ? "op_has_any" : "op_has_none");
  return t("op_" + op);
}
function specForRequest() {
  return {
    target: filterState.target, match: filterState.match, q: filterState.q,
    criteria: filterState.criteria.filter(c => c.field),
  };
}

async function renderHouseholds() {
  const view = document.getElementById("view");
  view.innerHTML = `<p class="muted">${esc(t("loading"))}</p>`;
  try { await loadFilterMeta(); } catch (e) { view.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
  // Basic search (name / NIC / house no) is the everyday tool and stays up front.
  // The criteria filter lives behind "Advanced search", which opens it in a popup;
  // while conditions are applied a small bar above the results says so.
  view.innerHTML = `
    <div class="toolbar">
      <div class="seg" role="tablist">
        <button class="${filterState.target === "households" ? "on" : ""}" data-target="households">${esc(t("households"))}</button>
        <button class="${filterState.target === "people" ? "on" : ""}" data-target="people">${esc(t("people"))}</button>
      </div>
      <div class="field grow"><input id="q" placeholder="${esc(t("search_ph"))}" value="${esc(filterState.q)}"></div>
      <button class="btn" id="qgo">${esc(t("search"))}</button>
      <button class="btn link" id="advOpen">${esc(t("advanced_search"))}<span class="adv-count" id="advCount"></span></button>
      <div class="spacer"></div>
      <button class="btn" id="newhh">+ ${esc(t("new_household"))}</button>
    </div>
    <div class="adv-bar" id="advBar" style="display:none">
      <span id="advSummary"></span>
      <button class="btn link sm" id="advEdit">${esc(t("edit"))}</button>
      <button class="btn link sm" id="advClear">${esc(t("clear_filter"))}</button>
    </div>
    <div class="result-bar">
      <strong id="resCount"></strong><span class="muted" id="resNote"></span>
      <span class="spacer"></span>
      <button class="btn sec sm" id="expCsv">${esc(t("export_csv"))}</button>
      <button class="btn sec sm" id="expPdf">${esc(t("export_pdf"))}</button>
    </div>
    <div id="hhlist"><p class="muted">${esc(t("loading"))}</p></div>`;

  const activeCount = () => filterState.criteria.filter(c => c.field).length;
  const drawAdvState = () => {
    const n = activeCount();
    view.querySelector("#advCount").textContent = n ? String(n) : "";
    view.querySelector("#advCount").style.display = n ? "" : "none";
    view.querySelector("#advBar").style.display = n ? "" : "none";
    view.querySelector("#advSummary").textContent = t("adv_active").replace("{n}", n) +
      (n > 1 ? " · " + t(filterState.match === "any" ? "match_any" : "match_all") : "");
  };

  const load = async () => {
    filterState.q = val("#q");
    drawAdvState();
    const box = document.getElementById("hhlist");
    let res;
    try { res = await api("POST", "/api/filter?lang=" + state.lang, specForRequest()); }
    catch (e) { box.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    const unit = res.target === "people" ? t("people") : t("households");
    view.querySelector("#resCount").textContent = `${t("results")}: ${res.total} ${unit.toLowerCase()}`;
    view.querySelector("#resNote").textContent = res.total > res.shown
      ? " · " + t("showing_first").replace("{n}", res.shown).replace("{total}", res.total) : "";
    if (!res.rows.length) {
      const msg = activeCount() || filterState.q ? t("no_matches") : t("no_results");
      box.innerHTML = `<div class="card"><div class="empty">${esc(msg)}</div></div>`; return;
    }
    box.innerHTML = `<div class="table-wrap"><table><thead><tr>${res.columns.map(c => `<th>${esc(c.label)}</th>`).join("")}</tr></thead>
      <tbody>${res.rows.map((r, i) => `<tr data-id="${esc(res.household_ids[i])}">${r.map((v, j) =>
        `<td>${res.columns[j].key === "member_count" ? `<span class="pill">${esc(v)}</span>` : (esc(v) || "—")}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`;
    box.querySelectorAll("tr[data-id]").forEach(tr => tr.onclick = () => { state.view = { name: "household", id: tr.dataset.id }; renderCurrent(); });
  };

  view.querySelectorAll(".seg button").forEach(b => b.onclick = () => {
    filterState.target = b.dataset.target;
    view.querySelectorAll(".seg button").forEach(x => x.classList.toggle("on", x === b));
    load();
  });
  view.querySelector("#qgo").onclick = load;
  view.querySelector("#q").addEventListener("keydown", e => { if (e.key === "Enter") load(); });
  view.querySelector("#newhh").onclick = () => { state.view = { name: "household", id: null }; renderCurrent(); };
  view.querySelector("#advOpen").onclick = () => advancedSearchModal(load);
  view.querySelector("#advEdit").onclick = () => advancedSearchModal(load);
  view.querySelector("#advClear").onclick = () => { filterState.criteria = []; filterState.match = "all"; load(); };

  // exports use the exact same spec as the list on screen
  const exportURL = (path, extra) => {
    filterState.q = val("#q");
    return path + "?lang=" + encodeURIComponent(state.lang) + (extra || "") + "&spec=" + encodeURIComponent(JSON.stringify(specForRequest()));
  };
  view.querySelector("#expCsv").onclick = () => {
    const a = document.createElement("a");
    a.href = exportURL("/export/filter.csv"); a.download = "";
    document.body.appendChild(a); a.click(); a.remove();
  };
  view.querySelector("#expPdf").onclick = () => window.open(exportURL("/report/filter", "&print=1"), "_blank", "noopener");

  load();
}

// Advanced search popup: build criteria on a draft copy, so Cancel leaves the
// list as it was; Apply commits the draft and reloads the list (onApply).
async function advancedSearchModal(onApply) {
  const copy = c => ({ field: c.field, op: c.op, value: c.value || "", value2: c.value2 || "", values: (c.values || []).slice() });
  const draft = { match: filterState.match, criteria: filterState.criteria.map(copy) };
  if (!draft.criteria.length) draft.criteria.push(copy({ field: "", op: "" }));
  const saved = await api("GET", "/api/saved-filters").catch(() => []);

  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide filter-card">
    <div class="section-sub"><h2 style="margin:0;flex:1">${esc(t("advanced_search"))}</h2>
      <select id="savedSel" class="auto">
        <option value="">${esc(t("saved_filters"))}${saved.length ? ` (${saved.length})` : ""}</option>
        ${saved.map(s => `<option value="${esc(s.id)}">${esc(s.name)}</option>`).join("")}
      </select>
      <button class="btn danger sm" id="savedDel" title="${esc(t("delete"))}" style="display:none">${esc(t("delete"))}</button>
    </div>
    <p class="muted" style="margin:.4rem 0 .8rem">${esc(t("filter_help"))}</p>
    <div id="critRows"></div>
    <datalist id="villageList">${(filterMeta.villages || []).map(v => `<option value="${esc(v)}">`).join("")}</datalist>
    <div class="filter-actions">
      <button class="btn sec sm" id="addCrit">+ ${esc(t("add_condition"))}</button>
      <select id="matchSel" class="auto">
        <option value="all" ${draft.match === "all" ? "selected" : ""}>${esc(t("match_all"))}</option>
        <option value="any" ${draft.match === "any" ? "selected" : ""}>${esc(t("match_any"))}</option>
      </select>
    </div>
    <div class="row-actions">
      <button class="btn link" id="clearCrit">${esc(t("clear_filter"))}</button>
      <button class="btn sec" id="saveCrit">${esc(t("save_filter"))}</button>
      <span class="spacer"></span>
      <button class="btn sec" id="advCancel">${esc(t("cancel"))}</button>
      <button class="btn" id="applyCrit">${esc(t("apply_filter"))}</button>
    </div></div>`;
  document.body.appendChild(bg);

  const rowsBox = bg.querySelector("#critRows");
  const drawRows = () => {
    rowsBox.innerHTML = draft.criteria.map((c, i) => critRowHTML(c, i)).join("");
    rowsBox.querySelectorAll(".crit-row").forEach(row => wireCritRow(row, draft.criteria, drawRows));
  };
  drawRows();

  const close = () => { bg.remove(); document.removeEventListener("keydown", onKey); };
  const onKey = e => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  bg.onclick = e => { if (e.target === bg) close(); };
  bg.querySelector("#advCancel").onclick = close;
  bg.querySelector("#addCrit").onclick = () => { draft.criteria.push(copy({ field: "", op: "" })); drawRows(); };
  bg.querySelector("#matchSel").onchange = e => { draft.match = e.target.value; };
  bg.querySelector("#clearCrit").onclick = () => {
    draft.criteria = [copy({ field: "", op: "" })]; draft.match = "all";
    bg.querySelector("#matchSel").value = "all"; bg.querySelector("#savedSel").value = "";
    bg.querySelector("#savedDel").style.display = "none";
    drawRows();
  };
  bg.querySelector("#applyCrit").onclick = () => {
    filterState.criteria = draft.criteria.filter(c => c.field);
    filterState.match = draft.match;
    close(); onApply();
  };

  // saved filters load into the draft; Apply runs them
  const savedSel = bg.querySelector("#savedSel"), savedDel = bg.querySelector("#savedDel");
  savedSel.onchange = () => {
    const s = saved.find(x => x.id === savedSel.value);
    savedDel.style.display = s ? "" : "none";
    if (!s) return;
    let spec = {};
    try { spec = JSON.parse(s.spec); } catch (e) {}
    filterState.target = spec.target === "people" ? "people" : "households";
    document.querySelectorAll("#view .seg button").forEach(x => x.classList.toggle("on", x.dataset.target === filterState.target));
    if (spec.q !== undefined) { filterState.q = spec.q || ""; const q = document.getElementById("q"); if (q) q.value = filterState.q; }
    draft.match = spec.match === "any" ? "any" : "all";
    draft.criteria = (spec.criteria || []).map(copy);
    if (!draft.criteria.length) draft.criteria.push(copy({ field: "", op: "" }));
    bg.querySelector("#matchSel").value = draft.match;
    drawRows();
  };
  savedDel.onclick = async () => {
    if (!savedSel.value || !confirm(t("delete_saved_filter"))) return;
    try {
      await api("DELETE", "/api/saved-filters/" + savedSel.value);
      close(); advancedSearchModal(onApply);
    } catch (e) { toast(e.message); }
  };
  bg.querySelector("#saveCrit").onclick = async () => {
    const cur = saved.find(x => x.id === savedSel.value);
    const name = (prompt(t("filter_name_prompt"), cur ? cur.name : "") || "").trim();
    if (!name) return;
    filterState.q = val("#q");
    const spec = { target: filterState.target, match: draft.match, q: filterState.q, criteria: draft.criteria.filter(c => c.field) };
    try {
      await api("POST", "/api/saved-filters", { name, spec });
      toast(t("filter_saved"));
      const fresh = await api("GET", "/api/saved-filters").catch(() => saved);
      saved.splice(0, saved.length, ...fresh);
      savedSel.innerHTML = `<option value="">${esc(t("saved_filters"))} (${saved.length})</option>` +
        saved.map(s => `<option value="${esc(s.id)}">${esc(s.name)}</option>`).join("");
      const mine = saved.find(s => s.name === name);
      if (mine) { savedSel.value = mine.id; savedDel.style.display = ""; }
    } catch (e) { toast(e.message); }
  };
}

// close an open multi-select when clicking anywhere else
document.addEventListener("click", e => {
  document.querySelectorAll("details.multi[open]").forEach(d => { if (!d.contains(e.target)) d.removeAttribute("open"); });
});

function critRowHTML(c, i) {
  const fields = filterMeta.fields || [];
  const group = (lvl, label) => `<optgroup label="${esc(label)}">${fields.filter(f => f.level === lvl).map(f =>
    `<option value="${esc(f.key)}" ${f.key === c.field ? "selected" : ""}>${esc(t(f.label))}</option>`).join("")}</optgroup>`;
  const f = filterField(c.field);
  let opSel = "", valHTML = "";
  if (f) {
    if (!f.ops.includes(c.op)) c.op = f.ops[0];
    opSel = `<select class="c-op">${f.ops.map(o => `<option value="${o}" ${o === c.op ? "selected" : ""}>${esc(opLabel(f, o))}</option>`).join("")}</select>`;
    valHTML = critValueHTML(f, c);
  }
  return `<div class="crit-row" data-i="${i}">
    <select class="c-field"><option value="">${esc(t("choose_field"))}</option>${group("person", t("person_fields"))}${group("hh", t("household_fields"))}</select>
    ${opSel}<div class="c-val">${valHTML}</div>
    <button class="btn danger sm c-del" title="${esc(t("delete"))}">✕</button></div>`;
}

function critValueHTML(f, c) {
  const op = c.op;
  if (["empty", "not_empty", "yes", "no"].includes(op)) return "";
  if (f.kind === "text") {
    return `<input class="c-v1" value="${esc(c.value)}" ${f.key === "village" ? 'list="villageList"' : ""}>`;
  }
  if (f.kind === "number") {
    const one = n => `<input type="number" min="0" class="c-v${n}" value="${esc(n === 1 ? c.value : c.value2)}">`;
    return op === "between" ? `${one(1)}<span class="muted">${esc(t("and"))}</span>${one(2)}` : one(1);
  }
  const opts = fieldOptions(f);
  if (op === "in" || op === "not_in") {
    const chosen = new Set(c.values || []);
    const summary = opts.filter(o => chosen.has(o.code)).map(o => o.name).join(", ") || t("select_values");
    return `<details class="multi"><summary>${esc(summary)}</summary><div class="multi-list">${opts.map(o =>
      `<label><input type="checkbox" value="${esc(o.code)}" ${chosen.has(o.code) ? "checked" : ""}> ${esc(o.name)}</label>`).join("")}</div></details>`;
  }
  // ordinal single-value comparisons (income bracket / education)
  const sel = (n, v) => `<select class="c-v${n}"><option value=""></option>${opts.map(o =>
    `<option value="${esc(o.code)}" ${o.code === v ? "selected" : ""}>${esc(o.name)}</option>`).join("")}</select>`;
  return op === "between" ? `${sel(1, c.value)}<span class="muted">${esc(t("and"))}</span>${sel(2, c.value2)}` : sel(1, c.value);
}

function wireCritRow(row, list, redraw) {
  const c = list[Number(row.dataset.i)];
  row.querySelector(".c-field").onchange = e => { c.field = e.target.value; c.op = ""; c.value = ""; c.value2 = ""; c.values = []; redraw(); };
  const op = row.querySelector(".c-op");
  if (op) op.onchange = e => { c.op = e.target.value; redraw(); };
  const v1 = row.querySelector(".c-v1"), v2 = row.querySelector(".c-v2");
  if (v1) v1.oninput = v1.onchange = e => { c.value = e.target.value; };
  if (v2) v2.oninput = v2.onchange = e => { c.value2 = e.target.value; };
  const multi = row.querySelector(".multi");
  if (multi) multi.querySelectorAll("input").forEach(cb => cb.onchange = () => {
    c.values = Array.from(multi.querySelectorAll("input:checked")).map(x => x.value);
    const names = Array.from(multi.querySelectorAll("input:checked")).map(x => x.parentElement.textContent.trim());
    multi.querySelector("summary").textContent = names.join(", ") || t("select_values");
  });
  row.querySelector(".c-del").onclick = () => { list.splice(Number(row.dataset.i), 1); redraw(); };
}

// ---------- household detail / edit ----------
// Deleting a household takes its members, welfare enrolments and assets out of
// every list, search, report and count, so the officer gets a warning dialog
// that names the household and what goes with it before anything happens.
function confirmDeleteHousehold(id, H, memberCount) {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  const label = [H.household_number, H.head_name].filter(Boolean).join(" · ") || "—";
  bg.innerHTML = `<div class="modal" role="alertdialog" aria-labelledby="hdTitle" aria-describedby="hdWarn">
    <h2 id="hdTitle">${esc(t("delete_household_title"))}</h2>
    <div class="warn-box" id="hdWarn">
      <strong>⚠ ${esc(t("delete_household_warn"))}</strong>
      <p>${esc(t("delete_household_detail"))}</p>
    </div>
    <dl class="hd-facts">
      <dt>${esc(t("household_number"))} / ${esc(t("head_name"))}</dt><dd>${esc(label)}</dd>
      <dt>${esc(t("members"))}</dt><dd>${esc(String(memberCount))}</dd>
    </dl>
    <div class="row-actions">
      <button class="btn sec" id="hd_cancel">${esc(t("cancel"))}</button>
      <button class="btn danger-solid" id="hd_ok">${esc(t("delete_household"))}</button></div></div>`;
  document.body.appendChild(bg);
  const close = () => { bg.remove(); document.removeEventListener("keydown", onKey); };
  const onKey = e => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  bg.querySelector("#hd_cancel").onclick = close;
  bg.onclick = e => { if (e.target === bg) close(); };
  bg.querySelector("#hd_cancel").focus();
  const ok = bg.querySelector("#hd_ok");
  ok.onclick = async () => {
    ok.disabled = true;
    try {
      await api("DELETE", "/api/households/" + id);
      close();
      toast(t("household_deleted"));
      state.view = { name: "households" }; renderCurrent();
    } catch (e) { ok.disabled = false; toast(e.message); }
  };
}

async function renderHousehold(id) {
  const view = document.getElementById("view");
  let hh = { household: {}, housing: {}, members: [], welfare: [] };
  if (id) hh = await api("GET", "/api/households/" + id);
  const H = hh.household || {}, HS = hh.housing || {};
  const hhDivId = id ? H.gn_division_id : state.activeDivision;
  const hhDivLabel = divLabel(state.myDivisions.find(d => d.id === hhDivId) || activeDiv());

  view.innerHTML = `
    <div class="toolbar" style="margin-bottom:0">
      <button class="btn sec sm" id="back">← ${esc(t("back"))}</button>
      ${id ? `<a class="btn sec sm" href="/report/household/${esc(id)}?lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("print_report"))}</a>` : ""}
      ${id ? `<span class="spacer"></span><button class="btn danger-outline sm" id="h_del">🗑 ${esc(t("delete_household"))}</button>` : ""}
    </div>
    <div class="card" style="margin-top:.8rem">
      <h2>${esc(t("household_info"))}</h2>
      <div class="grid g3">
        <div class="field"><label>${esc(t("gn_division"))}</label><input value="${esc(hhDivLabel)}" readonly></div>
        <div class="field"><label>${esc(t("household_number"))}</label><input id="h_hn" value="${esc(H.household_number)}"></div>
        <div class="field"><label>${esc(t("head_name"))}</label><input id="h_head" value="${esc(H.head_name)}"></div>
        <div class="field"><label>${esc(t("village"))}</label><input id="h_village" value="${esc(H.village)}"></div>
        <div class="field"><label>${esc(t("phone_mobile"))}</label><input id="h_mobile" value="${esc(H.phone_mobile)}"></div>
        <div class="field"><label>${esc(t("phone_home"))}</label><input id="h_home" value="${esc(H.phone_home)}"></div>
        <div class="field" style="grid-column:1/-1"><label>${esc(t("address"))}</label><input id="h_addr" value="${esc(H.address)}"></div>
      </div>
      <h3>${esc(t("housing_info"))}</h3>
      <div class="grid g3">
        <div class="field"><label>${esc(t("house_type"))}</label><select id="h_housetype">${options("house_type", HS.house_type, true)}</select></div>
        <div class="field"><label>${esc(t("wall_type"))}</label><select id="h_wall">${options("wall_type", HS.wall_type, true)}</select></div>
        <div class="field"><label>${esc(t("roof_type"))}</label><select id="h_roof">${options("roof_type", HS.roof_type, true)}</select></div>
        <div class="field"><label>${esc(t("floor_type"))}</label><select id="h_floor">${options("floor_type", HS.floor_type, true)}</select></div>
        <div class="field"><label>${esc(t("toilet_type"))}</label><select id="h_toilet">${options("toilet_type", HS.toilet_type, true)}</select></div>
        <div class="field"><label>${esc(t("drinking_water"))}</label><select id="h_water">${options("water_source", HS.drinking_water, true)}</select></div>
        <div class="field"><label>${esc(t("cooking_fuel"))}</label><select id="h_fuel">${options("cooking_fuel", HS.cooking_fuel, true)}</select></div>
        <div class="field"><label>${esc(t("garbage_disposal"))}</label><select id="h_garbage">${options("garbage_disposal", HS.garbage_disposal, true)}</select></div>
        <div class="field"><label>${esc(t("has_electricity"))}</label><select id="h_elec">
          <option value="">${esc(t("none_selected"))}</option>
          <option value="1" ${String(HS.has_electricity) === "1" ? "selected" : ""}>${esc(t("yes"))}</option>
          <option value="0" ${String(HS.has_electricity) === "0" ? "selected" : ""}>${esc(t("no"))}</option></select></div>
      </div>
      <div class="row-actions"><button class="btn" id="h_save">${esc(t("save"))}</button></div>
    </div>
    <div class="card" id="membersCard"></div>
    <div class="card" id="welfareCard"></div>
    <div class="card" id="assetsCard"></div>`;

  root.querySelector("#back").onclick = () => { state.view = { name: "households" }; renderCurrent(); };

  const save = async () => {
    const body = {
      gn_division_id: hhDivId,
      household_number: val("#h_hn"), head_name: val("#h_head"), village: val("#h_village"),
      phone_mobile: val("#h_mobile"), phone_home: val("#h_home"), address: val("#h_addr"),
      housing: {
        house_type: root.querySelector("#h_housetype").value, wall_type: root.querySelector("#h_wall").value,
        roof_type: root.querySelector("#h_roof").value, floor_type: root.querySelector("#h_floor").value,
        toilet_type: root.querySelector("#h_toilet").value, drinking_water: root.querySelector("#h_water").value,
        cooking_fuel: root.querySelector("#h_fuel").value, garbage_disposal: root.querySelector("#h_garbage").value,
        has_electricity: root.querySelector("#h_elec").value === "" ? null : Number(root.querySelector("#h_elec").value),
      },
    };
    try {
      if (id) { await api("PUT", "/api/households/" + id, body); toast(t("saved")); }
      else { const r = await api("POST", "/api/households", body); state.view = { name: "household", id: r.id }; renderCurrent(); toast(t("saved")); }
    } catch (e) { toast(e.message); }
  };
  root.querySelector("#h_save").onclick = save;
  if (id) root.querySelector("#h_del").onclick = () => confirmDeleteHousehold(id, H, (hh.members || []).length);

  renderMembers(id, hh);
  renderWelfare(id, hh.welfare || []);
  renderAssets(id);
}

function renderMembers(householdId, hh) {
  const members = hh.members || [], former = hh.former_members || [];
  const card = document.getElementById("membersCard");
  if (!householdId) { card.innerHTML = `<p class="muted">${esc(t("members_in_household"))} — ${esc(t("save"))} ${esc(t("household_info")).toLowerCase()} first.</p>`; return; }
  card.innerHTML = `
    <div class="section-sub"><h3>${esc(t("members_in_household"))}</h3><button class="btn sec sm" id="addMember">+ ${esc(t("add_member"))}</button></div>
    <table><thead><tr><th></th><th>${esc(t("full_name"))}</th><th>${esc(t("relationship"))}</th><th>${esc(t("nic"))}</th>
      <th>${esc(t("gender"))}</th><th>${esc(t("education_level"))}</th><th>${esc(t("employment_type"))}</th><th></th></tr></thead>
    <tbody>${members.length ? members.map(m => `<tr>
        <td>${m.photo_path ? `<img class="avatar" src="/api/members/${esc(m.id)}/photo?v=${esc(m.updated_at)}" alt="">` : `<span class="avatar avatar-ph">${esc((m.full_name_en || m.full_name_si || "?").trim().charAt(0).toUpperCase())}</span>`}</td>
        <td>${esc(m.full_name_en || m.full_name_si) || "—"}</td>
        <td>${esc(lookupName("relationship", m.relationship_to_head)) || "—"}</td>
        <td>${esc(m.nic) || "—"}</td>
        <td>${esc(lookupName("gender", m.gender)) || "—"}</td>
        <td>${esc(lookupName("education_level", m.education_level)) || "—"}</td>
        <td>${esc(lookupName("employment_type", m.employment_type)) || "—"}${m.employment_type === "pensioner" && m.pension_no ? `<div class="muted">${esc(t("pension_no"))}: ${esc(m.pension_no)}</div>` : ""}</td>
        <td class="row-btns"><button class="btn sec sm" data-edit="${esc(m.id)}">${esc(t("edit"))}</button>
          <button class="btn sec sm" data-exit="${esc(m.id)}">${esc(t("exit_record"))}</button>
          <button class="btn danger sm" data-del="${esc(m.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="8" class="empty">${former.length ? esc(t("household_vacated")) : "—"}</td></tr>`}</tbody></table>
    ${former.length ? `<div class="section-sub"><h3>${esc(t("former_members"))} (${former.length})</h3></div>
    <table id="formerMembers"><thead><tr><th>${esc(t("full_name"))}</th><th>${esc(t("nic"))}</th><th>${esc(t("exit_reason"))}</th><th>${esc(t("date"))}</th><th></th></tr></thead>
    <tbody>${former.map(x => `<tr><td>${esc(x.full_name_en || x.full_name_si) || "—"}</td><td>${esc(x.nic) || "—"}</td>
        <td>${exitReasonHTML(x)}</td><td>${esc(x.exit_date)}</td><td class="row-btns">${exitButtonsHTML(x)}</td></tr>`).join("")}</tbody></table>` : ""}`;
  wireExitButtons(card, former, () => reloadHousehold(householdId));
  card.querySelectorAll("[data-exit]").forEach(b => b.onclick = () =>
    exitModal(members.find(m => m.id === b.dataset.exit), { members, headName: (hh.household || {}).head_name }, () => { state.view = { name: "household", id: householdId }; renderCurrent(); }));
  card.querySelector("#addMember").onclick = () => memberModal(householdId, null);
  card.querySelectorAll("[data-edit]").forEach(b => b.onclick = () => memberModal(householdId, members.find(m => m.id === b.dataset.edit)));
  card.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete_member"))) return;
    await api("DELETE", "/api/members/" + b.dataset.del); reloadHousehold(householdId);
  });
}

function memberModal(householdId, m) {
  m = m || {};
  const flags = state.lookups["member_flag"] || [];
  const checked = new Set(); // flags not loaded per-member in list; left for future detail
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(m.id ? t("edit") : t("add_member"))}</h2>
    <div class="photo-edit">
      <div class="photo-frame" id="m_photo_frame">
        ${m.photo_path ? `<img src="/api/members/${esc(m.id)}/photo?v=${esc(m.updated_at)}" alt="">` : `<span class="photo-ph">${esc(t("no_photo"))}</span>`}
      </div>
      <div class="photo-actions">
        <label class="btn sec sm">${esc(t("choose_photo"))}<input type="file" id="m_photo_input" accept="image/jpeg,image/png,image/webp" hidden></label>
        <button type="button" class="btn danger sm" id="m_photo_remove" ${m.photo_path ? "" : "style=display:none"}>${esc(t("remove_photo"))}</button>
        <div class="muted">${esc(t("photo_hint"))}</div>
      </div>
    </div>
    <div class="grid g2">
      <div class="field"><label>${esc(t("full_name"))} (EN)</label><input id="m_en" value="${esc(m.full_name_en)}"></div>
      <div class="field"><label>${esc(t("full_name"))} (සිං)</label><input id="m_si" value="${esc(m.full_name_si)}"></div>
      <div class="field"><label>${esc(t("relationship"))}</label><select id="m_rel">${options("relationship", m.relationship_to_head, true)}</select></div>
      <div class="field"><label>${esc(t("nic"))}</label><input id="m_nic" value="${esc(m.nic)}"></div>
      <div class="field"><label>${esc(t("dob"))}</label><input id="m_dob" type="date" value="${esc(m.dob)}"></div>
      <div class="field"><label>${esc(t("gender"))}</label><select id="m_gender">${options("gender", m.gender, true)}</select></div>
      <div class="field"><label>${esc(t("religion"))}</label><select id="m_rel2">${options("religion", m.religion, true)}</select></div>
      <div class="field"><label>${esc(t("ethnicity"))}</label><select id="m_eth">${options("ethnicity", m.ethnicity, true)}</select></div>
      <div class="field"><label>${esc(t("education_level"))}</label><select id="m_edu">${options("education_level", m.education_level, true)}</select></div>
      <div class="field"><label>${esc(t("employment_type"))}</label><select id="m_emp">${options("employment_type", m.employment_type, true)}</select></div>
      <div class="field"><label>${esc(t("occupation"))}</label><input id="m_occ" value="${esc(m.occupation)}"></div>
    </div>
    <div class="grid g2" id="m_pension">
      <div class="field"><label>${esc(t("pension_scheme"))}</label><select id="m_pscheme">${options("pension_scheme", m.pension_scheme, true)}</select></div>
      <div class="field"><label>${esc(t("pension_no"))}</label><input id="m_pno" value="${esc(m.pension_no)}"></div>
      <div class="muted" style="grid-column:1/-1;margin:-.4rem 0 .6rem">${esc(t("pension_no_hint"))}</div>
    </div>
    <label>${esc(t("flags"))}</label>
    <div class="flag-row">${flags.map(f => `<label><input type="checkbox" value="${esc(f.code)}" ${checked.has(f.code) ? "checked" : ""}> ${esc(f.name)}</label>`).join("")}</div>
    <div class="row-actions"><button class="btn sec" id="m_cancel">${esc(t("cancel"))}</button><button class="btn" id="m_save">${esc(t("save"))}</button></div>
  </div>`;
  document.body.appendChild(bg);
  bg.querySelector("#m_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  // pension scheme + number only apply to pensioners
  const empSel = bg.querySelector("#m_emp");
  const syncPension = () => { bg.querySelector("#m_pension").style.display = empSel.value === "pensioner" ? "" : "none"; };
  empSel.onchange = syncPension; syncPension();

  // photo handling
  let photoFile = null, photoRemoved = false;
  const frame = bg.querySelector("#m_photo_frame");
  const removeBtn = bg.querySelector("#m_photo_remove");
  bg.querySelector("#m_photo_input").onchange = e => {
    const f = e.target.files[0];
    if (!f) return;
    if (f.size > 5 * 1024 * 1024) { toast(t("photo_too_large")); e.target.value = ""; return; }
    photoFile = f; photoRemoved = false;
    frame.innerHTML = `<img src="${URL.createObjectURL(f)}" alt="">`;
    removeBtn.style.display = "";
  };
  removeBtn.onclick = () => {
    photoFile = null; photoRemoved = true;
    frame.innerHTML = `<span class="photo-ph">${esc(t("no_photo"))}</span>`;
    removeBtn.style.display = "none";
    bg.querySelector("#m_photo_input").value = "";
  };

  bg.querySelector("#m_save").onclick = async () => {
    const q = s => bg.querySelector(s).value.trim();
    const body = {
      full_name_en: q("#m_en"), full_name_si: q("#m_si"), relationship_to_head: q("#m_rel"),
      nic: q("#m_nic"), dob: q("#m_dob"), gender: q("#m_gender"), religion: q("#m_rel2"),
      ethnicity: q("#m_eth"), education_level: q("#m_edu"), occupation: q("#m_occ"),
      employment_type: q("#m_emp"),
      pension_scheme: q("#m_emp") === "pensioner" ? q("#m_pscheme") : "",
      pension_no: q("#m_emp") === "pensioner" ? q("#m_pno") : "",
      flags: Array.from(bg.querySelectorAll(".flag-row input:checked")).map(c => c.value),
    };
    try {
      let mid = m.id;
      if (mid) await api("PUT", "/api/members/" + mid, body);
      else { const r = await api("POST", "/api/households/" + householdId + "/members", body); mid = r.id; }
      if (photoFile) {
        const fd = new FormData(); fd.append("photo", photoFile);
        const res = await fetch("/api/members/" + mid + "/photo", { method: "POST", body: fd });
        if (!res.ok) { const d = await res.json().catch(() => ({})); throw new Error(d.error || t("photo_upload_failed")); }
      } else if (photoRemoved && m.id) {
        await api("DELETE", "/api/members/" + mid + "/photo");
      }
      bg.remove(); reloadHousehold(householdId); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

async function renderWelfare(householdId, welfare) {
  const card = document.getElementById("welfareCard");
  if (!householdId) { card.innerHTML = ""; return; }
  const programs = await api("GET", "/api/welfare-programs").catch(() => []);
  const progName = p => p["name_" + state.lang] || p.name_en;
  card.innerHTML = `
    <div class="section-sub"><h3>${esc(t("welfare"))}</h3></div>
    <table><thead><tr><th>${esc(t("program"))}</th><th>${esc(t("welfare_ref"))}</th><th>${esc(t("amount"))}</th><th></th></tr></thead>
    <tbody>${welfare.length ? welfare.map(w => `<tr>
        <td>${esc(w.program_name)}</td><td>${esc(w.beneficiary_ref) || "—"}</td><td>${w.amount != null ? esc(w.amount) : "—"}</td>
        <td style="text-align:right"><button class="btn danger sm" data-delw="${esc(w.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="4" class="empty">—</td></tr>`}</tbody></table>
    <div class="toolbar" style="margin-top:.8rem">
      <div class="field"><label>${esc(t("program"))}</label><select id="w_prog">${programs.map(p => `<option value="${esc(p.id)}">${esc(progName(p))}</option>`).join("")}</select></div>
      <div class="field"><label>${esc(t("welfare_ref"))}</label><input id="w_ref" title="${esc(t("welfare_ref_hint"))}"></div>
      <div class="field"><label>${esc(t("amount"))}</label><input id="w_amt" type="number" step="0.01"></div>
      <button class="btn sec" id="w_add">+ ${esc(t("add_welfare"))}</button>
    </div>
    <div class="muted">${esc(t("welfare_ref_hint"))}</div>`;
  card.querySelectorAll("[data-delw]").forEach(b => b.onclick = async () => { await api("DELETE", "/api/welfare/" + b.dataset.delw); reloadHousehold(householdId); });
  card.querySelector("#w_add").onclick = async () => {
    const prog = card.querySelector("#w_prog").value; if (!prog) return;
    try {
      await api("POST", "/api/households/" + householdId + "/welfare", {
        program_id: prog, beneficiary_ref: card.querySelector("#w_ref").value.trim(),
        amount: parseFloat(card.querySelector("#w_amt").value) || 0,
      });
      reloadHousehold(householdId); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

async function reloadHousehold(id) {
  const hh = await api("GET", "/api/households/" + id);
  renderMembers(id, hh);
  renderWelfare(id, hh.welfare || []);
  renderAssets(id);
}

// ---------- assets & economy ----------
const ASSET_SECTIONS = [
  { coll: "land_holding", title: "land_holdings", fields: [
    { k: "land_class", t: "land_class", type: "lookup", cat: "land_class" },
    { k: "tenure_type", t: "land_tenure", type: "lookup", cat: "land_tenure" },
    { k: "acres", t: "acres", type: "number" }, { k: "roods", t: "roods", type: "number" }, { k: "perches", t: "perches", type: "number" },
    { k: "is_main", t: "is_main", type: "bool" }, { k: "notes", t: "notes", type: "text" } ] },
  { coll: "land_crop", title: "crops", fields: [
    { k: "crop_type", t: "crop_type", type: "lookup", cat: "crop_type" },
    { k: "extent_or_trees", t: "extent_or_trees", type: "text" }, { k: "is_main", t: "is_main", type: "bool" } ] },
  { coll: "paddy_cultivation", title: "paddy", fields: [
    { k: "season", t: "season", type: "lookup", cat: "paddy_season" }, { k: "extent", t: "extent_or_trees", type: "text" }, { k: "method", t: "method", type: "text" } ] },
  { coll: "livestock", title: "livestock", fields: [
    { k: "animal_type", t: "animal_type", type: "lookup", cat: "livestock_type" }, { k: "count", t: "count", type: "number" } ] },
  { coll: "poultry", title: "poultry", fields: [
    { k: "poultry_type", t: "poultry_type", type: "lookup", cat: "poultry_type" }, { k: "count", t: "count", type: "number" } ] },
  { coll: "appliance", title: "appliances", fields: [
    { k: "appliance_type", t: "appliance_type", type: "lookup", cat: "appliance_type" }, { k: "count", t: "count", type: "number" } ] },
  { coll: "vehicle", title: "vehicles", fields: [
    { k: "vehicle_type", t: "vehicle_type", type: "lookup", cat: "vehicle_type" }, { k: "registration_no", t: "registration_no", type: "text" },
    { k: "count", t: "count", type: "number" }, { k: "income_use", t: "income_use", type: "bool" } ] },
  { coll: "equipment", title: "equipment", fields: [
    { k: "equipment_type", t: "equipment_type", type: "lookup", cat: "equipment_type" }, { k: "count", t: "count", type: "number" }, { k: "income_use", t: "income_use", type: "bool" } ] },
  { coll: "permit", title: "permits", fields: [
    { k: "permit_type", t: "permit_type", type: "lookup", cat: "permit_type" }, { k: "permit_no", t: "permit_no", type: "text" },
    { k: "holder_name", t: "holder_name", type: "text" }, { k: "valid_until", t: "valid_until", type: "date" } ] },
  { coll: "loan", title: "loans", fields: [
    { k: "is_microfinance", t: "microfinance", type: "bool" }, { k: "provider", t: "provider", type: "lookup", cat: "loan_provider" }, { k: "details", t: "details", type: "text" } ] },
  { coll: "state_aid", title: "state_aid", fields: [
    { k: "project", t: "project", type: "text" }, { k: "year", t: "year", type: "number" }, { k: "aid_item", t: "aid_item", type: "text" }, { k: "progress", t: "progress", type: "text" } ] },
  { coll: "income_source", title: "income_sources", fields: [
    { k: "source_type", t: "source_type", type: "lookup", cat: "income_source" } ] },
  { coll: "monthly_expense", title: "monthly_expenses", fields: [
    { k: "category", t: "expense_category", type: "lookup", cat: "expense_category" }, { k: "amount", t: "amount", type: "number" } ] },
];

function assetCell(f, row) {
  const v = row[f.k];
  if (f.type === "bool") return (String(v) === "1" || v === true) ? esc(t("yes")) : (v == null || v === "" ? "—" : esc(t("no")));
  if (f.type === "lookup") return esc(lookupName(f.cat, v)) || "—";
  return (v == null || v === "") ? "—" : esc(v);
}

async function renderAssets(householdId) {
  const card = document.getElementById("assetsCard");
  if (!card) return;
  if (!householdId) { card.innerHTML = ""; return; }
  const data = await api("GET", "/api/households/" + householdId + "/assets").catch(() => ({}));
  const fin = (data && data.household_finance) || {};
  let html = `<div class="section-sub"><h3>${esc(t("assets_economy"))}</h3></div>
    <div class="toolbar">
      <div class="field grow"><label>${esc(t("monthly_income_bracket"))}</label>
        <select id="fin_bracket">${options("income_bracket", fin.monthly_income_bracket, true)}</select></div>
      <button class="btn sec" id="fin_save">${esc(t("save"))}</button>
    </div>`;
  for (const sec of ASSET_SECTIONS) {
    const rows = (data && data[sec.coll]) || [];
    html += `<div class="section-sub" style="margin-top:1rem"><h4>${esc(t(sec.title))}</h4>
        <button class="btn sec sm" data-add="${sec.coll}">+ ${esc(t("add_row"))}</button></div>
      <table><thead><tr>${sec.fields.map(f => `<th>${esc(t(f.t))}</th>`).join("")}<th></th></tr></thead>
      <tbody>${rows.length ? rows.map(r => `<tr>
          ${sec.fields.map(f => `<td>${assetCell(f, r)}</td>`).join("")}
          <td style="text-align:right"><button class="btn sec sm" data-edit="${sec.coll}|${esc(r.id)}">${esc(t("edit"))}</button>
            <button class="btn danger sm" data-del="${sec.coll}|${esc(r.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
        : `<tr><td colspan="${sec.fields.length + 1}" class="empty">—</td></tr>`}</tbody></table>`;
  }
  card.innerHTML = html;
  card.querySelector("#fin_save").onclick = async () => {
    try { await api("PUT", "/api/households/" + householdId + "/finance", { monthly_income_bracket: card.querySelector("#fin_bracket").value }); toast(t("saved")); }
    catch (e) { toast(e.message); }
  };
  card.querySelectorAll("[data-add]").forEach(b => b.onclick = () => assetModal(householdId, b.dataset.add, null));
  card.querySelectorAll("[data-edit]").forEach(b => b.onclick = () => {
    const [coll, rid] = b.dataset.edit.split("|");
    const row = ((data && data[coll]) || []).find(x => x.id === rid);
    assetModal(householdId, coll, row);
  });
  card.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    const [coll, rid] = b.dataset.del.split("|");
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/assets/" + coll + "/" + rid); renderAssets(householdId);
  });
}

function assetModal(householdId, coll, row) {
  row = row || {};
  const sec = ASSET_SECTIONS.find(s => s.coll === coll);
  const inputFor = (f) => {
    const id = "a_" + f.k;
    if (f.type === "lookup") return `<select id="${id}">${options(f.cat, row[f.k], true)}</select>`;
    if (f.type === "bool") return `<select id="${id}">
        <option value="">${esc(t("none_selected"))}</option>
        <option value="1" ${String(row[f.k]) === "1" || row[f.k] === true ? "selected" : ""}>${esc(t("yes"))}</option>
        <option value="0" ${String(row[f.k]) === "0" || row[f.k] === false ? "selected" : ""}>${esc(t("no"))}</option></select>`;
    if (f.type === "number") return `<input id="${id}" type="number" step="any" value="${esc(row[f.k])}">`;
    if (f.type === "date") return `<input id="${id}" type="date" value="${esc(row[f.k])}">`;
    return `<input id="${id}" value="${esc(row[f.k])}">`;
  };
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal"><h2>${esc(row.id ? t("edit") : t("add_row"))} — ${esc(t(sec.title))}</h2>
    <div class="grid g2">${sec.fields.map(f => `<div class="field"><label>${esc(t(f.t))}</label>${inputFor(f)}</div>`).join("")}</div>
    <div class="row-actions"><button class="btn sec" id="a_cancel">${esc(t("cancel"))}</button><button class="btn" id="a_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.querySelector("#a_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#a_save").onclick = async () => {
    const body = {};
    for (const f of sec.fields) {
      const el = bg.querySelector("#a_" + f.k);
      let v = el.value;
      if (f.type === "number") v = v === "" ? null : Number(v);
      else if (f.type === "bool") v = v === "" ? null : Number(v);
      else v = v.trim();
      body[f.k] = v;
    }
    try {
      if (row.id) await api("PUT", "/api/assets/" + coll + "/" + row.id, body);
      else await api("POST", "/api/households/" + householdId + "/assets/" + coll, body);
      bg.remove(); renderAssets(householdId); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

// ---------- issue / feedback reporting ----------
function buildMailto(email) {
  return "mailto:" + encodeURIComponent(email.to) +
    "?subject=" + encodeURIComponent(email.subject) +
    "&body=" + encodeURIComponent(email.body);
}

async function copyText(text) {
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) { await navigator.clipboard.writeText(text); return true; }
  } catch (e) {}
  try {
    const ta = document.createElement("textarea");
    ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
    document.body.appendChild(ta); ta.focus(); ta.select();
    const ok = document.execCommand("copy"); ta.remove(); return ok;
  } catch (e) { return false; }
}

// Second step: after a report is saved, help the officer send it out.
function issueSendStep(bg, id, email) {
  bg.querySelector(".modal").innerHTML = `
    <h2>${esc(t("report_issue"))}</h2>
    <p class="muted">${esc(t("issue_saved_help"))}</p>
    <div class="field"><label>${esc(t("issue_send_to"))}</label>
      <input id="iv_to" value="${esc(email.to)}" readonly></div>
    <div class="field"><label>${esc(t("issue_email_preview"))}</label>
      <textarea id="iv_body" rows="8" readonly style="font-family:monospace;font-size:.8rem">${esc(email.subject + "\n\n" + email.body)}</textarea></div>
    <div class="row-actions" style="flex-wrap:wrap;gap:.5rem">
      <button class="btn sec" id="iv_copy">${esc(t("issue_copy"))}</button>
      <a class="btn" id="iv_open" href="${esc(buildMailto(email))}">${esc(t("issue_open_mail"))}</a>
      <button class="btn sec" id="iv_mark">${esc(t("issue_mark_sent"))}</button>
      <button class="btn sec" id="iv_done">${esc(t("close"))}</button>
    </div>`;
  const m = bg.querySelector(".modal");
  m.querySelector("#iv_copy").onclick = async () => {
    const ok = await copyText(email.subject + "\n\n" + email.body);
    toast(ok ? t("issue_copied") : t("issue_copy_failed"));
  };
  m.querySelector("#iv_mark").onclick = async () => {
    try { await api("PUT", "/api/issues/" + id, { status: "sent" }); toast(t("saved")); } catch (e) { toast(e.message); }
    bg.remove();
    if (state.view.name === "settings") renderSettings();
  };
  m.querySelector("#iv_done").onclick = () => {
    bg.remove();
    if (state.view.name === "settings") renderSettings();
  };
}

function issueModal() {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(t("report_issue"))}</h2>
    <p class="muted">${esc(t("issue_intro"))}</p>
    <div class="grid g2">
      <div class="field"><label>${esc(t("issue_type"))}</label>
        <select id="iss_type">
          <option value="bug">${esc(t("issue_type_bug"))}</option>
          <option value="suggestion">${esc(t("issue_type_suggestion"))}</option>
          <option value="question">${esc(t("issue_type_question"))}</option>
        </select></div>
      <div class="field"><label>${esc(t("issue_title"))} *</label><input id="iss_title"></div>
    </div>
    <div class="field"><label>${esc(t("issue_desc"))}</label>
      <textarea id="iss_desc" rows="5" placeholder="${esc(t("issue_desc_ph"))}"></textarea></div>
    <p class="muted" style="font-size:.8rem">${esc(t("issue_diag_note"))}</p>
    <div class="row-actions"><button class="btn sec" id="iss_cancel">${esc(t("cancel"))}</button>
      <button class="btn" id="iss_save">${esc(t("issue_submit"))}</button></div>
  </div>`;
  document.body.appendChild(bg);
  bg.querySelector("#iss_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#iss_save").onclick = async () => {
    const title = bg.querySelector("#iss_title").value.trim();
    if (!title) { toast(t("issue_title_required")); return; }
    try {
      const r = await api("POST", "/api/issues", {
        report_type: bg.querySelector("#iss_type").value,
        title,
        description: bg.querySelector("#iss_desc").value.trim(),
      });
      issueSendStep(bg, r.id, r.email);
    } catch (e) { toast(e.message); }
  };
}

const ISSUE_STATUSES = ["open", "sent", "acknowledged", "resolved"];

async function renderIssuesCard(view) {
  const card = view.querySelector("#issuesCard");
  if (!card) return;
  const cfg = await api("GET", "/api/issues/config").catch(() => ({ issue_email: "" }));
  const rows = await api("GET", "/api/issues").catch(() => []);
  card.innerHTML = `
    <h2>${esc(t("issue_reports"))}</h2>
    <p class="muted">${esc(t("issue_reports_help"))}</p>
    <div class="toolbar">
      <div class="field grow"><label>${esc(t("issue_recipient"))}</label>
        <input id="iss_email" value="${esc(cfg.issue_email)}" placeholder="group@example.com"></div>
      <button class="btn sec" id="iss_email_save">${esc(t("save"))}</button>
    </div>
    <table><thead><tr>
      <th>${esc(t("date"))}</th><th>${esc(t("issue_type"))}</th><th>${esc(t("issue_title"))}</th>
      <th>${esc(t("status"))}</th><th>${esc(t("user"))}</th><th></th></tr></thead>
    <tbody>${rows.length ? rows.map(r => `<tr>
        <td>${esc(fmtTime(r.created_at))}</td>
        <td>${esc(t("issue_type_" + r.report_type) || r.report_type)}</td>
        <td>${esc(r.title)}</td>
        <td><span class="badge badge-${esc(r.status)}">${esc(t("issue_status_" + r.status) || r.status)}</span></td>
        <td>${esc(r.username || "")}</td>
        <td style="text-align:right;white-space:nowrap">
          <button class="btn sec sm" data-send="${esc(r.id)}">${esc(t("issue_send"))}</button>
          <select class="sm-select" data-status="${esc(r.id)}">
            ${ISSUE_STATUSES.map(st => `<option value="${st}" ${r.status === st ? "selected" : ""}>${esc(t("issue_status_" + st) || st)}</option>`).join("")}
          </select>
          <button class="btn danger sm" data-del="${esc(r.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="6" class="empty">${esc(t("issue_none"))}</td></tr>`}</tbody></table>`;

  card.querySelector("#iss_email_save").onclick = async () => {
    try { await api("PUT", "/api/issues/config", { issue_email: card.querySelector("#iss_email").value.trim() }); toast(t("saved")); }
    catch (e) { toast(e.message); }
  };
  card.querySelectorAll("[data-send]").forEach(b => b.onclick = async () => {
    try {
      const email = await api("GET", "/api/issues/" + b.dataset.send + "/email");
      const bg = document.createElement("div"); bg.className = "modal-bg";
      bg.innerHTML = `<div class="modal"></div>`;
      document.body.appendChild(bg);
      bg.onclick = e => { if (e.target === bg) bg.remove(); };
      issueSendStep(bg, b.dataset.send, email);
    } catch (e) { toast(e.message); }
  });
  card.querySelectorAll("[data-status]").forEach(sel => sel.onchange = async () => {
    try { await api("PUT", "/api/issues/" + sel.dataset.status, { status: sel.value }); toast(t("saved")); renderIssuesCard(view); }
    catch (e) { toast(e.message); }
  });
  card.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/issues/" + b.dataset.del); renderIssuesCard(view);
  });
}

// ---------- settings: application log + retention ----------
const LOG_CATEGORIES = ["", "auth", "admin", "error", "sync", "system"];
const LOG_LEVELS = ["", "info", "warn", "error"];
const logFilter = { level: "", category: "", q: "" };

function fmtBytes(n) {
  n = Number(n) || 0;
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + " KB";
  return (n / (1024 * 1024)).toFixed(1) + " MB";
}
function fmtTime(s) { return (s || "").replace("T", " ").replace("Z", ""); }

async function renderSettings() {
  const view = document.getElementById("view");
  const cfg = await api("GET", "/api/admin/log-config").catch(() => ({ retention_days: 180, app_log_count: 0, audit_log_count: 0, archives: [] }));
  view.innerHTML = `
    <div class="grid g3">
      <div class="stat"><div class="n">${cfg.app_log_count}</div><div class="l">${esc(t("app_log_entries"))}</div></div>
      <div class="stat"><div class="n">${cfg.audit_log_count}</div><div class="l">${esc(t("audit_log_entries"))}</div></div>
      <div class="stat"><div class="n">${(cfg.archives || []).length}</div><div class="l">${esc(t("archived_files"))}</div></div>
    </div>
    <div class="card" id="myDivisionsCard"></div>
    <div class="card" id="officerCard"></div>
    <div class="card" id="handoverCard"></div>
    <div class="card" id="updateCard"></div>
    <div class="card" id="issuesCard"></div>
    <div class="card" id="backupsCard"></div>
    <div class="card">
      <h2>${esc(t("log_retention"))}</h2>
      <p class="muted">${esc(t("log_retention_help"))}</p>
      <div class="toolbar">
        <div class="field"><label>${esc(t("retention_days"))}</label>
          <input id="ret_days" type="number" min="1" max="3650" value="${esc(cfg.retention_days)}"></div>
        <button class="btn" id="ret_save">${esc(t("save"))}</button>
        <button class="btn sec" id="ret_sweep">${esc(t("run_cleanup"))}</button>
        <a class="btn sec" href="/api/admin/logs/export">${esc(t("export_csv"))}</a>
      </div>
      ${(cfg.archives || []).length ? `<h3 style="margin-top:1rem">${esc(t("archived_files"))}</h3>
        <table><thead><tr><th>${esc(t("file"))}</th><th>${esc(t("size"))}</th><th>${esc(t("date"))}</th></tr></thead>
        <tbody>${cfg.archives.map(a => `<tr><td>${esc(a.name)}</td><td>${esc(fmtBytes(a.size_bytes))}</td><td>${esc(fmtTime(a.modified_at))}</td></tr>`).join("")}</tbody></table>` : ""}
    </div>
    <div class="card">
      <h2>${esc(t("application_log"))}</h2>
      <p class="muted">${esc(t("application_log_help"))}</p>
      <div class="toolbar">
        <div class="field"><label>${esc(t("log_level"))}</label>
          <select id="f_level">${LOG_LEVELS.map(l => `<option value="${l}" ${logFilter.level === l ? "selected" : ""}>${l ? esc(t("level_" + l)) : esc(t("all"))}</option>`).join("")}</select></div>
        <div class="field"><label>${esc(t("category"))}</label>
          <select id="f_cat">${LOG_CATEGORIES.map(c => `<option value="${c}" ${logFilter.category === c ? "selected" : ""}>${c ? esc(t("cat_" + c)) : esc(t("all"))}</option>`).join("")}</select></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="f_q" value="${esc(logFilter.q)}"></div>
      </div>
      <div id="logTable"></div>
    </div>`;

  view.querySelector("#ret_save").onclick = async () => {
    const days = Number(view.querySelector("#ret_days").value);
    try { await api("PUT", "/api/admin/log-config", { retention_days: days }); toast(t("saved")); renderSettings(); }
    catch (e) { toast(e.message); }
  };
  view.querySelector("#ret_sweep").onclick = async () => {
    if (!confirm(t("run_cleanup_confirm"))) return;
    try { const r = await api("POST", "/api/admin/logs/sweep"); toast(t("saved")); renderSettings(); }
    catch (e) { toast(e.message); }
  };
  const reload = () => loadLogTable(view);
  view.querySelector("#f_level").onchange = e => { logFilter.level = e.target.value; reload(); };
  view.querySelector("#f_cat").onchange = e => { logFilter.category = e.target.value; reload(); };
  let deb;
  view.querySelector("#f_q").oninput = e => { logFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(reload, 250); };
  loadLogTable(view);
  renderMyDivisionsCard(view);
  renderOfficerCard(view);
  renderHandoverCard(view);
  renderUpdateCard(view);
  pollUpdate();
  renderIssuesCard(view);
  renderBackupsCard(view);
}

// ---------- settings: scheduled local backups ----------
let backupPoll = null;
async function renderBackupsCard(view) {
  const card = view.querySelector("#backupsCard");
  if (!card) return;
  clearTimeout(backupPoll);
  let d;
  try { d = await api("GET", "/api/admin/backups"); }
  catch (e) { card.innerHTML = `<h2>${esc(t("backups"))}</h2><p class="muted">${esc(e.message)}</p>`; return; }
  const c = d.config, st = d.status || {};
  const keepLabel = k => (k || []).map(r => `<span class="badge badge-info">${esc(t("backup_keep_" + r))}</span>`).join(" ");
  let statusLine = "";
  if (st.running) statusLine = `<p><span class="badge badge-warn">${esc(t("backup_running"))}</span></p>`;
  else if (st.last_run_at && !st.last_ok) statusLine = `<p><span class="badge badge-error">${esc(t("backup_failed"))}</span> ${esc(st.last_run_at)} — ${esc(st.last_error || "")}</p>`;
  else if (st.last_run_at) statusLine = `<p class="muted">${esc(t("backup_last_ok"))}: ${esc(st.last_run_at)} (${esc(st.last_file || "")})</p>`;
  card.innerHTML = `
    <h2>${esc(t("backups"))}</h2>
    <p class="muted">${esc(t("backups_help"))}</p>
    <div class="toolbar">
      <label class="check"><input type="checkbox" id="bk_en" ${c.enabled ? "checked" : ""}> ${esc(t("backup_enabled"))}</label>
    </div>
    <div class="toolbar">
      <div class="field grow"><label>${esc(t("backup_folder"))}</label>
        <input id="bk_dir" value="${esc(c.dir || "")}" placeholder="${esc(d.default_dir)}"></div>
    </div>
    <p class="muted" style="margin-top:-.5rem">${esc(t("backup_folder_help"))}</p>
    <div class="toolbar">
      <div class="field"><label>${esc(t("backup_keep_daily_n"))}</label><input id="bk_d" type="number" min="0" max="365" value="${esc(c.keep_daily)}"></div>
      <div class="field"><label>${esc(t("backup_keep_weekly_n"))}</label><input id="bk_w" type="number" min="0" max="365" value="${esc(c.keep_weekly)}"></div>
      <div class="field"><label>${esc(t("backup_keep_monthly_n"))}</label><input id="bk_m" type="number" min="0" max="365" value="${esc(c.keep_monthly)}"></div>
      <button class="btn" id="bk_save">${esc(t("save"))}</button>
      <button class="btn sec" id="bk_run" ${st.running ? "disabled" : ""}>${esc(t("backup_now"))}</button>
      <button class="btn sec" id="bk_restore">${esc(t("restore_backup"))}</button>
    </div>
    ${statusLine}
    <h3>${esc(t("backup_files"))} · ${d.backups.length} · ${esc(fmtBytes(d.total_bytes))}</h3>
    <p class="muted">${esc(t("backup_location"))}: <code>${esc(d.dir)}</code></p>
    ${d.list_error ? `<p class="muted">${esc(d.list_error)}</p>` : ""}
    <table><thead><tr><th>${esc(t("date"))}</th><th>${esc(t("file"))}</th><th>${esc(t("size"))}</th><th>${esc(t("backup_kept_as"))}</th><th></th></tr></thead>
    <tbody>${d.backups.length ? d.backups.map(b => `<tr>
        <td>${esc(b.taken_at)}</td><td>${esc(b.name)}</td><td>${esc(fmtBytes(b.size_bytes))}</td>
        <td>${keepLabel(b.keep)}</td>
        <td style="text-align:right"><a class="btn sec sm" href="/api/admin/backups/${encodeURIComponent(b.name)}">${esc(t("download"))}</a></td></tr>`).join("")
      : `<tr><td colspan="5" class="empty">${esc(t("backup_none"))}</td></tr>`}</tbody></table>`;

  card.querySelector("#bk_restore").onclick = () => restoreModal(true);
  card.querySelector("#bk_save").onclick = async () => {
    try {
      await api("PUT", "/api/admin/backup-config", {
        enabled: card.querySelector("#bk_en").checked,
        dir: card.querySelector("#bk_dir").value.trim(),
        keep_daily: Number(card.querySelector("#bk_d").value),
        keep_weekly: Number(card.querySelector("#bk_w").value),
        keep_monthly: Number(card.querySelector("#bk_m").value),
      });
      toast(t("saved"));
      setTimeout(() => renderBackupsCard(view), 500);
    } catch (e) { toast(e.message); }
  };
  card.querySelector("#bk_run").onclick = async () => {
    try { await api("POST", "/api/admin/backups/run"); toast(t("backup_started")); renderBackupsCard(view); }
    catch (e) { toast(e.message); }
  };
  // while a backup runs, refresh until it finishes (stops if Settings is left)
  if (st.running) backupPoll = setTimeout(() => { if (document.body.contains(card)) renderBackupsCard(view); }, 2000);
}

// ---------- app updates (GitHub Releases; the officer approves every install) ----------
// The server checks for a newer release in the background; the page polls the
// local status and shows a banner. Nothing is downloaded until the officer
// clicks "Update now", and eGNnet only restarts when they click "Restart now".
const upd = { status: null, timer: null, dismissed: sessionStorage.getItem("updDismissed") || "" };

// "Later" / ✕ hides the banner until eGNnet is next opened (started_at changes
// on every start); a new state (e.g. installed → restart) shows it again.
function updKey(st) { return st ? st.started_at + "|" + st.state + ":" + ((st.latest || st.installed || {}).name || "") : ""; }
function updName(st) { const r = (st && (st.installed || st.latest)) || {}; return r.tag === "dev" ? (r.name || "dev") : (r.tag || r.name || ""); }

function scheduleUpdatePoll(ms) {
  clearTimeout(upd.timer);
  upd.timer = setTimeout(pollUpdate, ms);
}

async function pollUpdate() {
  try { upd.status = await api("GET", "/api/update/status"); } catch (e) { return scheduleUpdatePoll(5 * 60 * 1000); }
  renderUpdateBanner();
  if (state.view.name === "settings") renderUpdateCard(document.getElementById("view"));
  const s = upd.status.state;
  // fast while busy; every 10s until the first background check (≈20s after start) has run
  scheduleUpdatePoll(["downloading", "checking"].includes(s) ? 1000 : s === "idle" ? 10000 : 5 * 60 * 1000);
}

function updProgress(st) {
  const p = st.progress || {};
  return p.total > 0 ? Math.min(100, Math.round(100 * p.done / p.total)) + "%" : fmtBytes(p.done);
}

function renderUpdateBanner() {
  const el = document.getElementById("updateBanner");
  const st = upd.status;
  if (!el) return;
  const show = st && ["available", "downloading", "ready"].includes(st.state) || (st && st.state === "error" && st.latest);
  // dismissed banners stay hidden on other pages; Settings always shows a waiting update
  const hidden = upd.dismissed === updKey(st) && st.state !== "downloading" && state.view.name !== "settings";
  if (!show || hidden) { el.innerHTML = ""; return; }
  const name = esc(updName(st));
  let msg = "", btns = "";
  if (st.state === "available") {
    msg = t("update_available_msg").replace("{v}", name);
    btns = `<button class="btn sm" data-upd="install">${esc(t("update_now"))}</button>
      <button class="btn sec sm" data-upd="notes">${esc(t("update_whats_new"))}</button>
      <button class="btn sec sm" data-upd="later">${esc(t("update_later"))}</button>`;
  } else if (st.state === "downloading") {
    msg = t("update_downloading_msg").replace("{v}", name) + " " + esc(updProgress(st));
  } else if (st.state === "ready") {
    msg = t("update_ready_msg").replace("{v}", name);
    btns = `<button class="btn sm" data-upd="restart">${esc(t("update_restart_now"))}</button>
      <button class="btn sec sm" data-upd="later">${esc(t("update_later"))}</button>`;
  } else {
    msg = esc(t("update_failed_msg")) + " " + esc(st.error);
    btns = (st.error_code === "not_writable"
      ? `<a class="btn sm" href="${esc((st.latest && st.latest.url) || st.releases_url)}" target="_blank" rel="noopener">${esc(t("update_download_page"))}</a>`
      : `<button class="btn sm" data-upd="install">${esc(t("update_try_again"))}</button>`) +
      `<button class="btn sec sm" data-upd="later">${esc(t("update_later"))}</button>`;
  }
  el.innerHTML = `<div class="update-banner update-${esc(st.state)}"><span class="update-icon">⟳</span>
    <span class="update-msg">${msg}</span><span class="update-btns">${btns}</span>
    ${st.state !== "downloading" ? `<button class="update-close" data-upd="later" title="${esc(t("close"))}" aria-label="${esc(t("close"))}">✕</button>` : ""}</div>`;
  wireUpdateButtons(el);
}

function wireUpdateButtons(scope) {
  scope.querySelectorAll("[data-upd]").forEach(b => b.onclick = () => updateAction(b.dataset.upd));
}

async function updateAction(what) {
  const st = upd.status || {};
  try {
    if (what === "check") { upd.status = await api("POST", "/api/update/check"); toast(t(upd.status.state === "up_to_date" ? "update_up_to_date" : "update_checked")); }
    else if (what === "install") { upd.status = await api("POST", "/api/update/install"); }
    else if (what === "restart") { return restartForUpdate(); }
    else if (what === "notes") { return showUpdateNotes(st); }
    else if (what === "later") { upd.dismissed = updKey(st); sessionStorage.setItem("updDismissed", upd.dismissed); }
  } catch (e) { toast(e.message); }
  pollUpdate();
}

function showUpdateNotes(st) {
  const r = st.latest || st.installed || {};
  const bg = document.createElement("div"); bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal"><h2>${esc(t("update_whats_new"))}: ${esc(updName(st))}</h2>
    <div class="update-notes">${esc(r.notes || "")}</div>
    <div class="toolbar" style="margin-top:1rem;justify-content:flex-end">
      ${r.url ? `<a class="btn sec" href="${esc(r.url)}" target="_blank" rel="noopener">${esc(t("update_release_page"))}</a>` : ""}
      ${st.state === "available" ? `<button class="btn" data-upd="install">${esc(t("update_now"))}</button>` : ""}
      <button class="btn sec" data-close>${esc(t("close"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.onclick = e => { if (e.target === bg || e.target.hasAttribute("data-close")) bg.remove(); };
  bg.querySelectorAll("[data-upd]").forEach(b => b.onclick = () => { bg.remove(); updateAction(b.dataset.upd); });
}

// Restart: the server stops, starts the new exe and exits. In the app window
// the window is replaced; in a browser tab we wait for the new copy and reload.
async function restartForUpdate() {
  const before = await api("GET", "/api/version").catch(() => ({}));
  try { await api("POST", "/api/update/restart"); } catch (e) { return toast(e.message); }
  clearTimeout(upd.timer);
  const bg = document.createElement("div"); bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal"><h2>${esc(t("update_restarting"))}</h2><p class="muted">${esc(t("update_restarting_help"))}</p></div>`;
  document.body.appendChild(bg);
  const started = Date.now();
  const wait = async () => {
    try {
      const v = await fetch("/api/version", { cache: "no-store" }).then(r => r.json());
      if (v.version !== before.version || v.commit !== before.commit) return location.reload();
    } catch (e) {}
    if (Date.now() - started > 90000) {
      bg.querySelector(".modal").innerHTML = `<h2>${esc(t("update_restarting"))}</h2><p>${esc(t("update_restart_slow"))}</p>`;
      return;
    }
    setTimeout(wait, 1000);
  };
  setTimeout(wait, 1500);
}

// Settings → App updates card
function renderUpdateCard(view) {
  const el = view && view.querySelector("#updateCard");
  const st = upd.status;
  if (!el || !st) return;
  const chan = st.channel === "prod" ? t("update_channel_prod") : st.channel === "dev" ? t("update_channel_dev") : "—";
  const stateText = {
    idle: t("update_state_idle"), checking: t("update_state_checking"), up_to_date: t("update_up_to_date"),
    available: t("update_available_msg").replace("{v}", esc(updName(st))),
    downloading: t("update_downloading_msg").replace("{v}", esc(updName(st))) + " " + esc(updProgress(st)),
    ready: t("update_ready_msg").replace("{v}", esc(updName(st))),
    error: esc(t("update_failed_msg")) + " " + esc(st.error),
    unsupported: esc(t("update_unsupported")),
  }[st.state] || esc(st.state);
  const busy = ["checking", "downloading"].includes(st.state);
  el.innerHTML = `
    <h2>${esc(t("app_updates"))}</h2>
    <p class="muted">${esc(t("app_updates_help"))}</p>
    <table class="kv"><tbody>
      <tr><th>${esc(t("update_current_version"))}</th><td>${esc(st.current_version)} <small class="muted">(${esc(st.commit)})</small></td></tr>
      <tr><th>${esc(t("update_channel"))}</th><td>${esc(chan)}</td></tr>
      <tr><th>${esc(t("update_last_checked"))}</th><td>${esc(st.last_checked ? new Date(st.last_checked).toLocaleString() : t("update_never"))}</td></tr>
      <tr><th>${esc(t("status"))}</th><td>${stateText}</td></tr>
    </tbody></table>
    <div class="toolbar" style="margin-top:.8rem">
      ${st.state !== "unsupported" ? `<button class="btn sec" data-upd="check" ${busy || st.state === "ready" ? "disabled" : ""}>${esc(t("update_check_now"))}</button>` : ""}
      ${st.state === "available" || (st.state === "error" && st.latest && st.error_code !== "not_writable") ? `<button class="btn" data-upd="install">${esc(t("update_now"))}</button>` : ""}
      ${st.latest || st.installed ? `<button class="btn sec" data-upd="notes">${esc(t("update_whats_new"))}</button>` : ""}
      ${st.state === "ready" ? `<button class="btn" data-upd="restart">${esc(t("update_restart_now"))}</button>` : ""}
      <a class="btn sec" href="${esc(st.releases_url)}" target="_blank" rel="noopener">${esc(t("update_release_page"))}</a>
    </div>
    ${st.state !== "unsupported" ? `<label class="check-row"><input type="checkbox" id="upd_auto" ${st.auto_check ? "checked" : ""}> ${esc(t("update_auto_check"))}</label>` : ""}`;
  wireUpdateButtons(el);
  const auto = el.querySelector("#upd_auto");
  if (auto) auto.onchange = async () => {
    try { upd.status = await api("PUT", "/api/update/config", { auto_check: auto.checked }); toast(t("saved")); }
    catch (e) { toast(e.message); auto.checked = !auto.checked; }
  };
}

// ---------- settings: my GN divisions (add / remove after setup) ----------
function renderMyDivisionsCard(view) {
  const el = view.querySelector("#myDivisionsCard");
  if (!el) return;
  const many = state.myDivisions.length > 1;
  el.innerHTML = `
    <h2>${esc(t("my_divisions"))}</h2>
    <p class="muted">${esc(t("my_divisions_help"))}</p>
    <table><thead><tr><th>${esc(t("gn_division"))}</th><th>${esc(t("ds_division"))}</th><th></th></tr></thead>
    <tbody>${state.myDivisions.map(d => `<tr>
      <td><strong>${esc(divLabel(d))}</strong>${d.id === state.activeDivision ? ` <span class="badge badge-info">${esc(t("current_division"))}</span>` : ""}
        <br><small class="muted">${d.gn_no ? "" : esc(t("gn_no_missing")) + " · "}${esc(t("life_code"))}: ${esc(d.gn_code || "—")}</small></td>
      <td>${esc(dsLabel(d))}</td>
      <td class="row-actions" style="justify-content:flex-end;margin:0">
        <button class="btn sec sm" data-gnno="${esc(d.id)}">${esc(t("edit_gn_no"))}</button>
        ${d.id !== state.activeDivision ? `<button class="btn sec sm" data-switch="${esc(d.id)}">${esc(t("switch_to"))}</button>` : ""}
        ${many && d.id !== state.activeDivision ? `<button class="btn sec sm danger" data-remove="${esc(d.id)}">${esc(t("remove_division"))}</button>` : ""}
      </td></tr>`).join("")}</tbody></table>
    <div class="row-actions" style="justify-content:flex-start"><button class="btn" id="md_add">+ ${esc(t("add_division"))}</button></div>`;
  el.querySelector("#md_add").onclick = () => addDivisionModal();
  el.querySelectorAll("[data-switch]").forEach(b => b.onclick = async () => {
    try { await setActiveDivision(b.dataset.switch); state.view = { name: "settings" }; renderApp(); } catch (e) { toast(e.message); }
  });
  el.querySelectorAll("[data-gnno]").forEach(b => b.onclick = async () => {
    const d = state.myDivisions.find(x => x.id === b.dataset.gnno);
    const v = prompt(t("gn_no_prompt").replace("{name}", d["name_" + state.lang] || d.name_en), d.gn_no || "");
    if (v === null) return;
    try {
      await api("PUT", "/api/my-divisions/" + encodeURIComponent(d.id) + "/gn-no", { gn_no: v.trim() });
      state.myDivisions = await api("GET", "/api/my-divisions");
      toast(t("gn_no_saved"));
      renderApp();
    } catch (e) { toast(e.message); }
  });
  el.querySelectorAll("[data-remove]").forEach(b => b.onclick = async () => {
    const d = state.myDivisions.find(x => x.id === b.dataset.remove);
    if (!confirm(t("remove_division_confirm").replace("{name}", divLabel(d)))) return;
    try {
      await api("DELETE", "/api/my-divisions/" + encodeURIComponent(b.dataset.remove));
      state.myDivisions = await api("GET", "/api/my-divisions");
      toast(t("division_removed"));
      renderApp();
    } catch (e) { toast(e.message); }
  });
}

// Dialog to take on another GN division after setup. Reachable from
// Settings → My divisions and from the division switcher.
function addDivisionModal() {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide">
    <h2>${esc(t("add_division"))}</h2>
    <p class="muted">${esc(t("add_division_help"))}</p>
    <div id="ad_err"></div>
    ${divisionCascadeHTML("ad")}
    <label class="check"><input type="checkbox" id="ad_switch" checked> ${esc(t("switch_now"))}</label>
    <div class="row-actions"><button class="btn sec" id="ad_cancel">${esc(t("cancel"))}</button><button class="btn" id="ad_save">${esc(t("add_division"))}</button></div></div>`;
  document.body.appendChild(bg);
  const gn = wireDivisionCascade(bg, "ad");
  bg.querySelector("#ad_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#ad_save").onclick = async () => {
    const err = bg.querySelector("#ad_err");
    if (!gn.value) { err.innerHTML = `<div class="err">${esc(t("pick_gn_division"))}</div>`; return; }
    if (state.myDivisions.some(d => d.id === gn.value)) { err.innerHTML = `<div class="err">${esc(t("division_already_added"))}</div>`; return; }
    try {
      const res = await api("POST", "/api/my-divisions", { gn_division_id: gn.value, make_active: bg.querySelector("#ad_switch").checked });
      state.myDivisions = await api("GET", "/api/my-divisions");
      const switched = res.active_division && res.active_division !== state.activeDivision;
      state.activeDivision = res.active_division || state.activeDivision;
      bg.remove();
      toast(t("division_added"));
      if (switched || !state.view || !state.view.name) state.view = { name: "dashboard" };
      renderApp();
    } catch (e) { err.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  };
}

async function loadLogTable(view) {
  const el = view.querySelector("#logTable");
  if (!el) return;
  const qs = new URLSearchParams();
  if (logFilter.level) qs.set("level", logFilter.level);
  if (logFilter.category) qs.set("category", logFilter.category);
  if (logFilter.q) qs.set("q", logFilter.q);
  const rows = await api("GET", "/api/admin/logs?" + qs.toString()).catch(() => []);
  el.innerHTML = `<table><thead><tr>
      <th>${esc(t("time"))}</th><th>${esc(t("log_level"))}</th><th>${esc(t("category"))}</th>
      <th>${esc(t("user"))}</th><th>${esc(t("action"))}</th><th>${esc(t("detail"))}</th></tr></thead>
    <tbody>${rows.length ? rows.map(r => `<tr>
        <td>${esc(fmtTime(r.created_at))}</td>
        <td><span class="badge badge-${esc(r.level)}">${esc(t("level_" + r.level) || r.level)}</span></td>
        <td>${esc(t("cat_" + r.category) || r.category)}</td>
        <td>${esc(r.username || "")}</td>
        <td>${esc(r.action)}</td>
        <td>${esc(r.detail || "")}</td></tr>`).join("")
      : `<tr><td colspan="6" class="empty">—</td></tr>`}</tbody></table>`;
}

// ---------- office inventory ----------
// Two kinds of item: consumables (counted stock moved in/out) and fixed assets
// (each physical unit recorded on its own, with condition, location and history).
const invFilter = { division: "", q: "", kind: "" };
const ASSET_CONDITIONS = ["good", "fair", "needs_repair", "unusable"];
const ASSET_STATUSES = ["in_use", "in_store", "lent", "disposed"];
const ASSET_SOURCES = ["purchased", "ds_office", "donated", "other"];
const INV_CATEGORIES = ["cat_stationery", "cat_electrical", "cat_furniture", "cat_equipment", "cat_signage", "cat_cleaning"];
const condBadge = { good: "badge-resolved", fair: "badge-info", needs_repair: "badge-warn", unusable: "badge-error" };

async function renderInventory() {
  const view = document.getElementById("view");
  const seg = [["", t("all")], ["consumable", t("kind_consumables")], ["asset", t("kind_assets")]];
  view.innerHTML = `
    <div class="card">
      <div class="section-sub"><h2>${esc(t("inventory"))}</h2><button class="btn sec sm" id="inv_add">+ ${esc(t("add_item"))}</button></div>
      <div class="toolbar">
        <div class="field"><label>${esc(t("item_kind"))}</label><div class="seg" id="inv_kind">${seg.map(([k, l]) =>
          `<button type="button" data-k="${k}" class="${invFilter.kind === k ? "on" : ""}">${esc(l)}</button>`).join("")}</div></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="inv_q" value="${esc(invFilter.q)}" placeholder="${esc(t("item_name"))}, ${esc(t("asset_tag"))}…"></div>
      </div>
      <div id="invTable"></div>
    </div>`;
  let deb;
  view.querySelector("#inv_q").oninput = e => { invFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(() => loadInventory(view), 250); };
  view.querySelectorAll("#inv_kind button").forEach(b => b.onclick = () => {
    invFilter.kind = b.dataset.k;
    view.querySelectorAll("#inv_kind button").forEach(x => x.classList.toggle("on", x === b));
    loadInventory(view);
  });
  view.querySelector("#inv_add").onclick = () => itemModal(null);
  loadInventory(view);
}

async function loadInventory(view) {
  const el = view.querySelector("#invTable");
  if (!el) return;
  const qs = new URLSearchParams();
  if (invFilter.division) qs.set("division", invFilter.division);
  if (invFilter.q) qs.set("q", invFilter.q);
  if (invFilter.kind) qs.set("kind", invFilter.kind);
  const items = await api("GET", "/api/inventory?" + qs.toString()).catch(() => []);
  el.innerHTML = `<table><thead><tr>
      <th>${esc(t("item_name"))}</th><th>${esc(t("item_kind"))}</th><th>${esc(t("category"))}</th>
      <th>${esc(t("quantity"))}</th><th></th></tr></thead>
    <tbody>${items.length ? items.map(it => {
      const asset = it.item_kind === "asset";
      let qty;
      if (asset) {
        qty = `<strong>${esc(fmtNum(it.quantity))}</strong> ${esc(Number(it.quantity) === 1 ? t("unit_single") : t("units").toLowerCase())}` +
          (Number(it.attention_count) > 0 ? ` <span class="badge badge-warn">${esc(it.attention_count)} · ${esc(t("cond_needs_repair"))}</span>` : "");
      } else {
        const low = it.min_quantity != null && Number(it.quantity) <= Number(it.min_quantity);
        qty = `<strong>${esc(fmtNum(it.quantity))}</strong> ${esc(it.unit || "")}${low ? ` <span class="badge badge-warn">${esc(t("low_stock"))}</span>` : ""}`;
      }
      return `<tr>
        <td>${esc(it.name)}</td>
        <td><span class="badge ${asset ? "badge-acknowledged" : "badge-info"}">${esc(t(asset ? "kind_asset" : "kind_consumable"))}</span></td>
        <td>${esc(it.category) || "—"}</td>
        <td>${qty}</td>
        <td style="text-align:right;white-space:nowrap">
          ${asset ? `<button class="btn sec sm" data-units="${esc(it.id)}">${esc(t("units"))}</button>`
                  : `<button class="btn sec sm" data-mov="${esc(it.id)}">${esc(t("movements"))}</button>`}
          <button class="btn sec sm" data-edit="${esc(it.id)}">${esc(t("edit"))}</button>
          <button class="btn danger sm" data-del="${esc(it.id)}">${esc(t("delete"))}</button></td></tr>`;
    }).join("")
      : `<tr><td colspan="5" class="empty">${esc(t("no_items"))}</td></tr>`}</tbody></table>`;
  const find = id => items.find(i => i.id === id);
  el.querySelectorAll("[data-mov]").forEach(b => b.onclick = () => movementsModal(find(b.dataset.mov)));
  el.querySelectorAll("[data-units]").forEach(b => b.onclick = () => unitsModal(find(b.dataset.units)));
  el.querySelectorAll("[data-edit]").forEach(b => b.onclick = () => itemModal(find(b.dataset.edit)));
  el.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/inventory/" + b.dataset.del);
    loadInventory(view);
  });
}

function fmtNum(n) { n = Number(n) || 0; return Number.isInteger(n) ? String(n) : n.toFixed(2).replace(/\.?0+$/, ""); }

function optionsHTML(values, prefix, current, blank) {
  return (blank ? `<option value="">—</option>` : "") +
    values.map(v => `<option value="${v}" ${v === current ? "selected" : ""}>${esc(t(prefix + v))}</option>`).join("");
}

function itemModal(it) {
  it = it || {};
  const isNew = !it.id;
  let kind = it.item_kind || (invFilter.kind || "consumable");
  const kindLocked = !isNew && (Number(it.txn_count) > 0 || Number(it.unit_count) > 0);
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(isNew ? t("add_item") : t("edit"))}</h2>
    <div class="field"><label>${esc(t("item_kind"))}</label>
      <div class="seg" id="i_kind">${["consumable", "asset"].map(k =>
        `<button type="button" data-k="${k}" ${kindLocked && k !== kind ? "disabled" : ""}>${esc(t("kind_" + k))}</button>`).join("")}</div>
      <p class="muted" id="i_kind_hint" style="margin:.4rem 0 0"></p></div>
    <datalist id="inv_cats">${INV_CATEGORIES.map(c => `<option value="${esc(t(c))}">`).join("")}</datalist>
    <div class="grid g2">
      <div class="field"><label>${esc(t("item_name"))} *</label><input id="i_name" value="${esc(it.name)}"></div>
      <div class="field"><label>${esc(t("category"))}</label><input id="i_cat" list="inv_cats" value="${esc(it.category)}"></div>
      <div class="field k-cons"><label>${esc(t("unit"))}</label><input id="i_unit" value="${esc(it.unit)}" placeholder="${esc(t("unit_hint"))}"></div>
      <div class="field k-cons"><label>${esc(t("reorder_level"))}</label><input id="i_min" type="number" step="any" value="${esc(it.min_quantity)}"></div>
      ${isNew ? `<div class="field k-cons"><label>${esc(t("opening_quantity"))}</label><input id="i_open" type="number" step="any" value=""></div>
      <div class="field k-asset"><label>${esc(t("num_units"))}</label><input id="i_units" type="number" min="0" max="500" step="1" value="1"></div>
      <div class="field k-asset"><label>${esc(t("location"))}</label><input id="i_loc" placeholder="${esc(t("location_hint"))}"></div>
      <div class="field k-asset"><label>${esc(t("source"))}</label><select id="i_src">${optionsHTML(ASSET_SOURCES, "src_", "", true)}</select></div>
      <div class="field k-asset"><label>${esc(t("acquired_date"))}</label><input id="i_acq" type="date"></div>
      <p class="muted k-asset" style="grid-column:1/-1;margin:0">${esc(t("add_several_hint"))}</p>` : ""}
      <div class="field" style="grid-column:1/-1"><label>${esc(t("notes"))}</label><input id="i_notes" value="${esc(it.notes)}"></div>
    </div>
    ${kindLocked ? `<p class="muted">${esc(t("kind_locked"))}</p>` : ""}
    <div class="row-actions"><button class="btn sec" id="i_cancel">${esc(t("cancel"))}</button><button class="btn" id="i_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  const applyKind = () => {
    bg.querySelectorAll("#i_kind button").forEach(b => b.classList.toggle("on", b.dataset.k === kind));
    bg.querySelectorAll(".k-cons").forEach(e => e.style.display = kind === "consumable" ? "" : "none");
    bg.querySelectorAll(".k-asset").forEach(e => e.style.display = kind === "asset" ? "" : "none");
    bg.querySelector("#i_kind_hint").textContent = t("kind_" + kind + "_hint");
  };
  bg.querySelectorAll("#i_kind button").forEach(b => b.onclick = () => { if (!b.disabled) { kind = b.dataset.k; applyKind(); } });
  applyKind();
  bg.querySelector("#i_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#i_save").onclick = async () => {
    const q = s => { const e = bg.querySelector(s); return e ? e.value.trim() : ""; };
    const minV = q("#i_min");
    const cons = kind === "consumable";
    try {
      if (isNew) {
        const body = {
          gn_division_id: state.activeDivision, item_kind: kind, name: q("#i_name"),
          category: q("#i_cat"), notes: q("#i_notes"),
        };
        if (!body.name) return toast(t("item_name"));
        if (cons) {
          Object.assign(body, { unit: q("#i_unit"), min_quantity: minV === "" ? null : Number(minV),
            opening_quantity: q("#i_open") === "" ? 0 : Number(q("#i_open")) });
        } else {
          Object.assign(body, { units: q("#i_units") === "" ? 0 : parseInt(q("#i_units"), 10),
            location: q("#i_loc"), source: q("#i_src"), acquired_date: q("#i_acq") });
        }
        const r = await api("POST", "/api/inventory", body);
        bg.remove(); loadInventory(document.getElementById("view")); toast(t("saved"));
        if (!cons) unitsModal(Object.assign({ id: r.id }, body));
        return;
      }
      const body = { item_kind: kind, name: q("#i_name"), category: q("#i_cat"), notes: q("#i_notes") };
      if (cons) Object.assign(body, { unit: q("#i_unit"), min_quantity: minV === "" ? null : Number(minV) });
      await api("PUT", "/api/inventory/" + it.id, body);
      bg.remove(); loadInventory(document.getElementById("view")); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

// ---- fixed-asset units ----
async function unitsModal(it) {
  let showDisposed = false;
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide">
    <h2>${esc(t("units"))} — ${esc(it.name)}</h2>
    <div class="toolbar">
      <label class="check"><input type="checkbox" id="u_disp"> ${esc(t("show_disposed"))}</label>
      <div class="grow"></div>
      <button class="btn" id="u_add">+ ${esc(t("add_unit"))}</button>
    </div>
    <div id="u_list"></div>
    <div class="row-actions"><button class="btn sec" id="u_close">${esc(t("back"))}</button></div></div>`;
  document.body.appendChild(bg);
  const close = () => { bg.remove(); loadInventory(document.getElementById("view")); };
  bg.querySelector("#u_close").onclick = close;
  bg.onclick = e => { if (e.target === bg) close(); };
  const load = async () => {
    const units = await api("GET", "/api/inventory/" + it.id + "/units" + (showDisposed ? "?disposed=1" : "")).catch(() => []);
    bg.querySelector("#u_list").innerHTML = `<table><thead><tr>
        <th>${esc(t("asset_tag"))}</th><th>${esc(t("asset_description"))}</th><th>${esc(t("serial_no"))}</th>
        <th>${esc(t("location"))}</th><th>${esc(t("condition"))}</th><th>${esc(t("status"))}</th>
        <th>${esc(t("acquired_date"))}</th><th></th></tr></thead>
      <tbody>${units.length ? units.map(u => `<tr${u.status === "disposed" ? ' class="muted"' : ""}>
          <td style="white-space:nowrap"><strong>${esc(u.asset_tag)}</strong></td>
          <td>${esc(u.description) || "—"}</td>
          <td>${esc(u.serial_no) || "—"}</td>
          <td>${esc(u.location) || "—"}</td>
          <td><span class="badge ${condBadge[u.condition] || ""}">${esc(t("cond_" + u.condition))}</span></td>
          <td>${esc(t("st_" + u.status))}${u.status === "disposed" && u.disposed_date ? ` · ${esc(u.disposed_date)}` : ""}</td>
          <td>${esc(u.acquired_date) || "—"}</td>
          <td style="text-align:right;white-space:nowrap">
            <button class="btn sec sm" data-hist="${esc(u.id)}">${esc(t("history"))}</button>
            <button class="btn sec sm" data-uedit="${esc(u.id)}">${esc(t("edit"))}</button></td></tr>`).join("")
        : `<tr><td colspan="8" class="empty">${esc(t("no_units"))}</td></tr>`}</tbody></table>`;
    const find = id => units.find(u => u.id === id);
    bg.querySelectorAll("[data-uedit]").forEach(b => b.onclick = () => unitModal(it, find(b.dataset.uedit), load));
    bg.querySelectorAll("[data-hist]").forEach(b => b.onclick = () => unitHistoryModal(find(b.dataset.hist)));
  };
  bg.querySelector("#u_disp").onchange = e => { showDisposed = e.target.checked; load(); };
  bg.querySelector("#u_add").onclick = () => unitModal(it, null, load);
  load();
}

function unitModal(it, u, onSaved) {
  const isNew = !u;
  u = u || { condition: "good", status: "in_use" };
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(isNew ? t("add_unit") : t("edit_unit") + " · " + u.asset_tag)} — ${esc(it.name)}</h2>
    <div class="grid g2">
      ${isNew ? `<div class="field"><label>${esc(t("num_units"))}</label><input id="u_count" type="number" min="1" max="500" step="1" value="1"></div>` : ""}
      <div class="field u-single"><label>${esc(t("asset_tag"))}</label><input id="u_tag" value="${esc(u.asset_tag)}" placeholder="${esc(isNew ? t("asset_tag_hint") : "")}"></div>
      <div class="field u-single"><label>${esc(t("serial_no"))}</label><input id="u_serial" value="${esc(u.serial_no)}"></div>
      <div class="field"><label>${esc(t("asset_description"))}</label><input id="u_desc" value="${esc(u.description)}"></div>
      <div class="field"><label>${esc(t("location"))}</label><input id="u_loc" value="${esc(u.location)}" placeholder="${esc(t("location_hint"))}"></div>
      <div class="field"><label>${esc(t("condition"))}</label><select id="u_cond">${optionsHTML(ASSET_CONDITIONS, "cond_", u.condition)}</select></div>
      <div class="field"><label>${esc(t("status"))}</label><select id="u_status">${optionsHTML(ASSET_STATUSES, "st_", u.status)}</select></div>
      <div class="field"><label>${esc(t("acquired_date"))}</label><input id="u_acq" type="date" value="${esc(u.acquired_date)}"></div>
      <div class="field"><label>${esc(t("source"))}</label><select id="u_src">${optionsHTML(ASSET_SOURCES, "src_", u.source || "", true)}</select></div>
      <div class="field"><label>${esc(t("asset_value"))}</label><input id="u_val" type="number" min="0" step="any" value="${esc(u.value)}"></div>
      <div class="field u-disp" style="grid-column:1/-1"><label>${esc(t("disposal_note"))}</label><input id="u_dnote" value="${esc(u.disposal_note)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("notes"))}</label><input id="u_notes" value="${esc(u.notes)}"></div>
      ${isNew ? "" : `<div class="field"><label>${esc(t("change_date"))}</label><input id="u_edate" type="date"></div>
      <div class="field"><label>${esc(t("history_note"))}</label><input id="u_enote"></div>`}
    </div>
    <p class="muted u-multi" style="display:none">${esc(t("add_several_hint"))}</p>
    <div class="row-actions">
      ${isNew ? "" : `<button class="btn danger" id="u_del" style="margin-right:auto">${esc(t("delete"))}</button>`}
      <button class="btn sec" id="u_cancel">${esc(t("cancel"))}</button><button class="btn" id="u_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  const q = s => { const e = bg.querySelector(s); return e ? e.value.trim() : ""; };
  const sync = () => {
    const many = isNew && Number(q("#u_count")) > 1;
    bg.querySelectorAll(".u-single").forEach(e => e.style.display = many ? "none" : "");
    bg.querySelector(".u-multi").style.display = many ? "" : "none";
    bg.querySelector(".u-disp").style.display = q("#u_status") === "disposed" ? "" : "none";
  };
  if (isNew) bg.querySelector("#u_count").oninput = sync;
  bg.querySelector("#u_status").onchange = sync;
  sync();
  bg.querySelector("#u_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  if (!isNew) bg.querySelector("#u_del").onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    try { await api("DELETE", "/api/inventory-units/" + u.id); bg.remove(); onSaved(); } catch (e) { toast(e.message); }
  };
  bg.querySelector("#u_save").onclick = async () => {
    const val = q("#u_val");
    const body = {
      asset_tag: q("#u_tag"), serial_no: q("#u_serial"), description: q("#u_desc"), location: q("#u_loc"),
      condition: q("#u_cond"), status: q("#u_status"), acquired_date: q("#u_acq"), source: q("#u_src"),
      value: val === "" ? null : Number(val), notes: q("#u_notes"),
      disposal_note: q("#u_status") === "disposed" ? q("#u_dnote") : "",
    };
    try {
      if (isNew) {
        body.count = parseInt(q("#u_count"), 10) || 1;
        if (body.count > 1) { body.asset_tag = ""; body.serial_no = ""; }
        await api("POST", "/api/inventory/" + it.id + "/units", body);
      } else {
        if (!body.asset_tag) return toast(t("asset_tag"));
        body.event_date = q("#u_edate"); body.note = q("#u_enote");
        await api("PUT", "/api/inventory-units/" + u.id, body);
      }
      bg.remove(); onSaved(); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

async function unitHistoryModal(u) {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide">
    <h2>${esc(t("history"))} — ${esc(u.asset_tag)}${u.description ? " · " + esc(u.description) : ""}</h2>
    <div class="toolbar">
      <div class="field"><label>${esc(t("movement_type"))}</label><select id="h_type">
        ${["note", "inspected", "repaired"].map(k => `<option value="${k}">${esc(t("ev_" + k))}</option>`).join("")}</select></div>
      <div class="field"><label>${esc(t("date"))}</label><input id="h_date" type="date"></div>
      <div class="field grow"><label>${esc(t("notes"))}</label><input id="h_note"></div>
      <button class="btn" id="h_add">${esc(t("log_event"))}</button>
    </div>
    <div id="h_list"></div>
    <div class="row-actions"><button class="btn sec" id="h_close">${esc(t("back"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.querySelector("#h_close").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  // "good → needs_repair" → localized labels
  const word = w => {
    w = w.trim();
    for (const p of ["cond_", "st_", "src_"]) if (state.i18n[p + w]) return t(p + w);
    return w;
  };
  const detail = d => d ? d.split("→").map(word).join(" → ") : "";
  const load = async () => {
    const evs = await api("GET", "/api/inventory-units/" + u.id + "/events").catch(() => []);
    bg.querySelector("#h_list").innerHTML = `<table><thead><tr>
        <th>${esc(t("date"))}</th><th>${esc(t("movement_type"))}</th><th></th><th>${esc(t("notes"))}</th><th>${esc(t("author"))}</th></tr></thead>
      <tbody>${evs.length ? evs.map(e => `<tr>
          <td>${esc(e.event_date)}</td>
          <td>${esc(t("ev_" + e.event_type))}</td>
          <td>${esc(detail(e.detail)) || "—"}</td>
          <td>${esc(e.note) || "—"}</td>
          <td>${esc(e.author) || "—"}</td></tr>`).join("")
        : `<tr><td colspan="5" class="empty">—</td></tr>`}</tbody></table>`;
  };
  bg.querySelector("#h_add").onclick = async () => {
    try {
      await api("POST", "/api/inventory-units/" + u.id + "/events", {
        event_type: bg.querySelector("#h_type").value, event_date: bg.querySelector("#h_date").value,
        note: bg.querySelector("#h_note").value.trim(),
      });
      bg.querySelector("#h_note").value = "";
      await load(); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
  load();
}

async function movementsModal(it) {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide">
    <h2>${esc(t("movements"))} — ${esc(it.name)}</h2>
    <p class="muted">${esc(t("current_balance"))}: <strong id="mv_bal">${esc(fmtNum(it.quantity))}</strong> ${esc(it.unit || "")}</p>
    <div class="toolbar">
      <div class="field"><label>${esc(t("movement_type"))}</label><select id="mv_type">
        <option value="in">${esc(t("stock_in"))}</option>
        <option value="out">${esc(t("stock_out"))}</option>
        <option value="adjust">${esc(t("adjust"))}</option></select></div>
      <div class="field"><label>${esc(t("quantity"))}</label><input id="mv_qty" type="number" step="any"></div>
      <div class="field"><label>${esc(t("date"))}</label><input id="mv_date" type="date"></div>
      <div class="field grow"><label>${esc(t("reference"))}</label><input id="mv_ref"></div>
      <button class="btn" id="mv_add">${esc(t("record_movement"))}</button>
    </div>
    <div id="mv_list"></div>
    <div class="row-actions"><button class="btn sec" id="mv_close">${esc(t("back"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.querySelector("#mv_close").onclick = () => { bg.remove(); loadInventory(document.getElementById("view")); };
  bg.onclick = e => { if (e.target === bg) { bg.remove(); loadInventory(document.getElementById("view")); } };

  const loadTxns = async () => {
    const txns = await api("GET", "/api/inventory/" + it.id + "/txns").catch(() => []);
    const typeLabel = { in: t("stock_in"), out: t("stock_out"), adjust: t("adjust") };
    bg.querySelector("#mv_list").innerHTML = `<table><thead><tr>
        <th>${esc(t("date"))}</th><th>${esc(t("movement_type"))}</th><th>${esc(t("quantity"))}</th>
        <th>${esc(t("balance"))}</th><th>${esc(t("reference"))}</th><th>${esc(t("notes"))}</th></tr></thead>
      <tbody>${txns.length ? txns.map(x => `<tr>
          <td>${esc(x.txn_date || (x.created_at || "").slice(0, 10))}</td>
          <td>${esc(typeLabel[x.txn_type] || x.txn_type)}</td>
          <td>${x.txn_type === "out" ? "−" : (x.txn_type === "in" ? "+" : "=")}${esc(fmtNum(x.quantity))}</td>
          <td>${esc(fmtNum(x.balance_after))}</td>
          <td>${esc(x.reference) || "—"}</td>
          <td>${esc(x.note) || "—"}</td></tr>`).join("")
        : `<tr><td colspan="6" class="empty">—</td></tr>`}</tbody></table>`;
  };
  bg.querySelector("#mv_add").onclick = async () => {
    const qty = bg.querySelector("#mv_qty").value;
    if (qty === "" || Number(qty) <= 0) return toast(t("quantity"));
    try {
      const r = await api("POST", "/api/inventory/" + it.id + "/txns", {
        txn_type: bg.querySelector("#mv_type").value, quantity: Number(qty),
        reference: bg.querySelector("#mv_ref").value.trim(), txn_date: bg.querySelector("#mv_date").value,
      });
      it.quantity = r.balance_after;
      bg.querySelector("#mv_bal").textContent = fmtNum(r.balance_after);
      bg.querySelector("#mv_qty").value = ""; bg.querySelector("#mv_ref").value = "";
      await loadTxns(); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
  loadTxns();
}

// ---------- work diary / day-book ----------
const diaryFilter = { division: "", from: "", to: "", q: "" };

async function renderDiary() {
  const view = document.getElementById("view");
  view.innerHTML = `
    <div class="card">
      <div class="section-sub"><h2>${esc(t("diary"))}</h2><button class="btn sec sm" id="d_add">+ ${esc(t("add_entry"))}</button></div>
      <div class="toolbar">
        <div class="field"><label>${esc(t("from_date"))}</label><input id="d_from" type="date" value="${esc(diaryFilter.from)}"></div>
        <div class="field"><label>${esc(t("to_date"))}</label><input id="d_to" type="date" value="${esc(diaryFilter.to)}"></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="d_q" value="${esc(diaryFilter.q)}"></div>
      </div>
      <div id="diaryList"></div>
    </div>`;
  view.querySelector("#d_from").onchange = e => { diaryFilter.from = e.target.value; loadDiary(view); };
  view.querySelector("#d_to").onchange = e => { diaryFilter.to = e.target.value; loadDiary(view); };
  let deb;
  view.querySelector("#d_q").oninput = e => { diaryFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(() => loadDiary(view), 250); };
  view.querySelector("#d_add").onclick = () => diaryModal(null);
  loadDiary(view);
}

async function loadDiary(view) {
  const el = view.querySelector("#diaryList");
  if (!el) return;
  const qs = new URLSearchParams();
  if (diaryFilter.division) qs.set("division", diaryFilter.division);
  if (diaryFilter.from) qs.set("from", diaryFilter.from);
  if (diaryFilter.to) qs.set("to", diaryFilter.to);
  if (diaryFilter.q) qs.set("q", diaryFilter.q);
  const rows = await api("GET", "/api/diary?" + qs.toString()).catch(() => []);
  const multi = false; // workspace mode: one division at a time, so no division column
  el.innerHTML = `<table><thead><tr>
      <th>${esc(t("date"))}</th><th>${esc(t("category"))}</th><th>${esc(t("entry"))}</th>
      <th>${esc(t("author"))}</th>${multi ? `<th>${esc(t("gn_division"))}</th>` : ""}<th></th></tr></thead>
    <tbody>${rows.length ? rows.map(d => `<tr>
        <td>${esc(d.entry_date)}</td>
        <td>${esc(d.category) || "—"}</td>
        <td>${d.title ? `<strong>${esc(d.title)}</strong>` : ""}${d.title && d.note ? "<br>" : ""}${esc(d.note) || (d.title ? "" : "—")}</td>
        <td>${esc(d.author) || "—"}</td>
        ${multi ? `<td>${esc(gnPrefix(d) + d.division_name)}</td>` : ""}
        <td style="text-align:right"><button class="btn sec sm" data-edit="${esc(d.id)}">${esc(t("edit"))}</button>
          <button class="btn danger sm" data-del="${esc(d.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="${multi ? 6 : 5}" class="empty">${esc(t("no_entries"))}</td></tr>`}</tbody></table>`;
  el.querySelectorAll("[data-edit]").forEach(b => b.onclick = () => diaryModal(rows.find(x => x.id === b.dataset.edit)));
  el.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/diary/" + b.dataset.del); loadDiary(view);
  });
}

function diaryModal(d) {
  d = d || {};
  const isNew = !d.id;
  const today = new Date().toISOString().slice(0, 10);
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(isNew ? t("add_entry") : t("edit"))}</h2>
    <div class="grid g2">
      <div class="field"><label>${esc(t("date"))}</label><input id="d_m_date" type="date" value="${esc(d.entry_date || today)}"></div>
      <div class="field"><label>${esc(t("category"))}</label><input id="d_m_cat" value="${esc(d.category)}" placeholder="${esc(t("diary_cat_hint"))}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("title"))}</label><input id="d_m_title" value="${esc(d.title)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("note"))}</label><textarea id="d_m_note" rows="4">${esc(d.note)}</textarea></div>
    </div>
    <div class="row-actions"><button class="btn sec" id="d_m_cancel">${esc(t("cancel"))}</button><button class="btn" id="d_m_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.querySelector("#d_m_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#d_m_save").onclick = async () => {
    const q = s => { const e = bg.querySelector(s); return e ? e.value.trim() : ""; };
    const payload = { entry_date: q("#d_m_date"), category: q("#d_m_cat"), title: q("#d_m_title"), note: q("#d_m_note") };
    if (!payload.title && !payload.note) return toast(t("diary_need_text"));
    try {
      if (isNew) { payload.gn_division_id = state.activeDivision; await api("POST", "/api/diary", payload); }
      else await api("PUT", "/api/diary/" + d.id, payload);
      bg.remove(); loadDiary(document.getElementById("view")); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

// ---------- transfer-of-work log ----------
const transferFilter = { division: "", status: "", q: "" };

async function renderTransfers() {
  const view = document.getElementById("view");
  view.innerHTML = `
    <div class="card">
      <div class="section-sub"><h2>${esc(t("transfers"))}</h2><button class="btn sec sm" id="tr_add">+ ${esc(t("add_transfer"))}</button></div>
      <div class="toolbar">
        <div class="field"><label>${esc(t("status"))}</label><select id="tr_status">
          <option value="">${esc(t("all"))}</option>
          <option value="pending" ${transferFilter.status === "pending" ? "selected" : ""}>${esc(t("status_pending"))}</option>
          <option value="completed" ${transferFilter.status === "completed" ? "selected" : ""}>${esc(t("status_completed"))}</option></select></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="tr_q" value="${esc(transferFilter.q)}"></div>
      </div>
      <div id="transferList"></div>
    </div>`;
  view.querySelector("#tr_status").onchange = e => { transferFilter.status = e.target.value; loadTransfers(view); };
  let deb;
  view.querySelector("#tr_q").oninput = e => { transferFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(() => loadTransfers(view), 250); };
  view.querySelector("#tr_add").onclick = () => transferModal(null);
  loadTransfers(view);
}

async function loadTransfers(view) {
  const el = view.querySelector("#transferList");
  if (!el) return;
  const qs = new URLSearchParams();
  if (transferFilter.division) qs.set("division", transferFilter.division);
  if (transferFilter.status) qs.set("status", transferFilter.status);
  if (transferFilter.q) qs.set("q", transferFilter.q);
  const rows = await api("GET", "/api/transfers?" + qs.toString()).catch(() => []);
  const multi = false; // workspace mode: one division at a time, so no division column
  const stLabel = st => st === "completed" ? t("status_completed") : t("status_pending");
  el.innerHTML = `<table><thead><tr>
      <th>${esc(t("date"))}</th><th>${esc(t("subject"))}</th><th>${esc(t("from_officer"))} → ${esc(t("to_officer"))}</th>
      <th>${esc(t("status"))}</th>${multi ? `<th>${esc(t("gn_division"))}</th>` : ""}<th></th></tr></thead>
    <tbody>${rows.length ? rows.map(x => `<tr>
        <td>${esc(x.transfer_date)}</td>
        <td>${x.subject ? `<strong>${esc(x.subject)}</strong>` : "—"}${x.note ? `<br><span class="muted">${esc(x.note)}</span>` : ""}</td>
        <td>${esc(x.from_officer) || "—"} → ${esc(x.to_officer) || "—"}</td>
        <td><span class="badge badge-${x.status === "completed" ? "info" : "warn"}">${esc(stLabel(x.status))}</span></td>
        ${multi ? `<td>${esc(gnPrefix(x) + x.division_name)}</td>` : ""}
        <td style="text-align:right">
          ${x.status === "pending" ? `<button class="btn sec sm" data-done="${esc(x.id)}">${esc(t("mark_completed"))}</button>` : ""}
          <button class="btn sec sm" data-edit="${esc(x.id)}">${esc(t("edit"))}</button>
          <button class="btn danger sm" data-del="${esc(x.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="${multi ? 6 : 5}" class="empty">${esc(t("no_transfers"))}</td></tr>`}</tbody></table>`;
  el.querySelectorAll("[data-done]").forEach(b => b.onclick = async () => {
    await api("PUT", "/api/transfers/" + b.dataset.done, { status: "completed" }); loadTransfers(view); toast(t("saved"));
  });
  el.querySelectorAll("[data-edit]").forEach(b => b.onclick = () => transferModal(rows.find(x => x.id === b.dataset.edit)));
  el.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/transfers/" + b.dataset.del); loadTransfers(view);
  });
}

function transferModal(x) {
  x = x || {};
  const isNew = !x.id;
  const today = new Date().toISOString().slice(0, 10);
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal">
    <h2>${esc(isNew ? t("add_transfer") : t("edit"))}</h2>
    <div class="grid g2">
      <div class="field"><label>${esc(t("date"))}</label><input id="tr_m_date" type="date" value="${esc(x.transfer_date || today)}"></div>
      <div class="field"><label>${esc(t("from_officer"))}</label><input id="tr_m_from" value="${esc(x.from_officer)}"></div>
      <div class="field"><label>${esc(t("to_officer"))}</label><input id="tr_m_to" value="${esc(x.to_officer)}"></div>
      <div class="field"><label>${esc(t("status"))}</label><select id="tr_m_status">
        <option value="pending" ${x.status !== "completed" ? "selected" : ""}>${esc(t("status_pending"))}</option>
        <option value="completed" ${x.status === "completed" ? "selected" : ""}>${esc(t("status_completed"))}</option></select></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("subject"))} *</label><input id="tr_m_subject" value="${esc(x.subject)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("note"))}</label><textarea id="tr_m_note" rows="3">${esc(x.note)}</textarea></div>
    </div>
    <div class="row-actions"><button class="btn sec" id="tr_m_cancel">${esc(t("cancel"))}</button><button class="btn" id="tr_m_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  bg.querySelector("#tr_m_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#tr_m_save").onclick = async () => {
    const q = s => { const e = bg.querySelector(s); return e ? e.value.trim() : ""; };
    const payload = {
      transfer_date: q("#tr_m_date"), from_officer: q("#tr_m_from"), to_officer: q("#tr_m_to"),
      subject: q("#tr_m_subject"), note: q("#tr_m_note"), status: bg.querySelector("#tr_m_status").value,
    };
    if (!payload.subject) return toast(t("subject"));
    try {
      if (isNew) { payload.gn_division_id = state.activeDivision; await api("POST", "/api/transfers", payload); }
      else await api("PUT", "/api/transfers/" + x.id, payload);
      bg.remove(); loadTransfers(document.getElementById("view")); toast(t("saved"));
    } catch (e) { toast(e.message); }
  };
}

// ---------- deaths and departures ----------
// exits.go. A person who died or left stays on record but is no longer a
// current resident; this register lists them for a period, with totals.
const exitFilter = { period: "year", reason: "", from: "", to: "", q: "" };
const EXIT_PERIODS = ["month", "last_month", "year", "last_year", "all", "custom"];

function isoDate(d) { return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`; }

// fills from/to for a named period ("custom" keeps the dates as typed)
function applyExitPeriod() {
  const n = new Date(), y = n.getFullYear(), m = n.getMonth();
  const range = {
    month: [new Date(y, m, 1), new Date(y, m + 1, 0)], last_month: [new Date(y, m - 1, 1), new Date(y, m, 0)],
    year: [new Date(y, 0, 1), new Date(y, 11, 31)], last_year: [new Date(y - 1, 0, 1), new Date(y - 1, 11, 31)],
  }[exitFilter.period];
  if (range) [exitFilter.from, exitFilter.to] = range.map(isoDate);
  else if (exitFilter.period === "all") exitFilter.from = exitFilter.to = "";
}

function exitReasonHTML(x) {
  const extra = [x.reason_other, x.destination && `${t("exit_destination")}: ${x.destination}`, x.reference_no && `${t(x.reason === "deceased" ? "exit_reference_death" : "exit_reference")}: ${x.reference_no}`, x.note].filter(Boolean);
  return `<span class="badge badge-${x.reason === "deceased" ? "error" : "warn"} badge-text">${esc(lookupName("exit_reason", x.reason))}</span>` +
    (extra.length ? `<div class="muted">${extra.map(esc).join(" · ")}</div>` : "");
}
function exitButtonsHTML(x) {
  return `${x.reason !== "deceased" && !x.return_date ? `<button class="btn sec sm" data-xret="${esc(x.exit_id)}">${esc(t("exit_return"))}</button>` : ""}
    <button class="btn sec sm" data-xedit="${esc(x.exit_id)}">${esc(t("edit"))}</button>
    <button class="btn danger sm" data-xundo="${esc(x.exit_id)}">${esc(t("exit_undo"))}</button>`;
}
function wireExitButtons(scope, rows, onDone) {
  const row = id => rows.find(x => x.exit_id === id);
  scope.querySelectorAll("[data-xedit]").forEach(b => b.onclick = () => exitModal(row(b.dataset.xedit), null, onDone));
  scope.querySelectorAll("[data-xret]").forEach(b => b.onclick = () => exitReturnModal(row(b.dataset.xret), onDone));
  scope.querySelectorAll("[data-xundo]").forEach(b => b.onclick = async () => {
    if (!confirm(t("exit_undo_confirm"))) return;
    try { await api("DELETE", "/api/exits/" + b.dataset.xundo); toast(t("saved")); onDone(); } catch (e) { toast(e.message); }
  });
}

// exitModal records that person p died or left, or edits the entry when p
// already has one (p.exit_id). household = { members, headName } is only given
// for a new entry: it offers the others who left too and a new head.
function exitModal(p, household, onDone) {
  const isNew = !p.exit_id;
  const name = m => m.full_name_en || m.full_name_si || "—";
  const others = isNew ? household.members.filter(m => m.id !== p.id) : [];
  const isHead = m => m.relationship_to_head === "head" || Number(m.is_head) === 1 || (household.headName && name(m) === household.headName);
  const bg = modalShell(`<h2>${esc(t(isNew ? "exit_title" : "exit_title_edit"))}</h2>
    <p style="margin:-.5rem 0 .6rem"><strong>${esc(name(p))}</strong>${p.nic ? ` <span class="muted">· ${esc(p.nic)}</span>` : ""}</p>
    ${isNew ? `<p class="muted">${esc(t("exit_explain"))}</p>` : ""}
    <div id="x_err"></div>
    <div class="grid g2">
      <div class="field"><label>${esc(t("exit_reason"))} *</label><select id="x_reason">${options("exit_reason", p.reason, true)}</select></div>
      <div class="field"><label><span id="x_date_l"></span> *</label><input id="x_date" type="date" max="${isoDate(new Date())}" value="${esc(p.exit_date)}"></div>
      <div class="field" id="x_other_w" style="grid-column:1/-1"><label>${esc(t("exit_reason_other"))} *</label><input id="x_other" value="${esc(p.reason_other)}"></div>
      <div class="field" id="x_dest_w"><label>${esc(t("exit_destination"))}</label><input id="x_dest" value="${esc(p.destination)}"></div>
      <div class="field"><label id="x_ref_l"></label><input id="x_ref" value="${esc(p.reference_no)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("note"))}</label><input id="x_note" value="${esc(p.note)}"></div>
    </div>
    ${others.length ? `<div id="x_also_w"><label>${esc(t("exit_also"))}</label>
      <div class="flag-row" id="x_also">${others.map(m => `<label><input type="checkbox" value="${esc(m.id)}"> ${esc(name(m))}</label>`).join("")}</div></div>
    <div class="field" id="x_head_w" style="margin-top:.8rem"><label>${esc(t("exit_new_head"))}</label><select id="x_head"></select>
      <div class="muted">${esc(t("exit_new_head_hint"))}</div></div>` : ""}
    <div class="row-actions"><button class="btn sec" id="x_cancel">${esc(t("cancel"))}</button><button class="btn" id="x_save">${esc(t("save"))}</button></div>`);
  const $ = s => bg.querySelector(s);
  const close = () => bg.remove();
  $("#x_cancel").onclick = close;
  bg.onclick = e => { if (e.target === bg) close(); };

  const also = () => $("#x_also") && $("#x_reason").value !== "deceased" ? Array.from($("#x_also").querySelectorAll("input:checked")).map(c => c.value) : [];
  const sync = () => {
    const r = $("#x_reason").value, dead = r === "deceased";
    $("#x_date_l").textContent = t(dead ? "exit_date_death" : r ? "exit_date_left" : "exit_date");
    $("#x_ref_l").textContent = t(dead ? "exit_reference_death" : "exit_reference");
    $("#x_other_w").style.display = r === "other" ? "" : "none";
    $("#x_dest_w").style.display = dead || r === "missing" ? "none" : "";
    if (!others.length) return;
    $("#x_also_w").style.display = r && !dead ? "" : "none";
    const leaving = also(), staying = others.filter(m => !leaving.includes(m.id));
    const headLeaves = isHead(p) || others.some(m => leaving.includes(m.id) && isHead(m));
    const cur = $("#x_head").value;
    $("#x_head").innerHTML = `<option value="">${esc(t("none_selected"))}</option>` + staying.map(m => `<option value="${esc(m.id)}" ${m.id === cur ? "selected" : ""}>${esc(name(m))}</option>`).join("");
    $("#x_head_w").style.display = headLeaves && staying.length ? "" : "none";
    if (!headLeaves) $("#x_head").value = "";
  };
  $("#x_reason").onchange = () => { showErr($("#x_err"), ""); sync(); };
  if ($("#x_also")) $("#x_also").onchange = sync;
  sync();

  $("#x_save").onclick = async () => {
    const q = s => $(s).value.trim();
    const body = { reason: q("#x_reason"), exit_date: q("#x_date"), reason_other: q("#x_other"), reference_no: q("#x_ref"), note: q("#x_note"),
      destination: $("#x_dest_w").style.display === "none" ? "" : q("#x_dest") };
    if (!body.reason) return showErr($("#x_err"), t("exit_need_reason"));
    if (body.reason === "other" && !body.reason_other) return showErr($("#x_err"), t("exit_reason_other"));
    if (!body.exit_date) return showErr($("#x_err"), t("exit_need_date"));
    if (others.length) { body.also_members = also(); body.new_head_id = $("#x_head").value; }
    $("#x_save").disabled = true;
    try {
      if (isNew) await api("POST", "/api/members/" + p.id + "/exit", body);
      else await api("PUT", "/api/exits/" + p.exit_id, body);
      close(); toast(t(isNew ? "exit_saved" : "saved")); onDone();
    } catch (e) { $("#x_save").disabled = false; showErr($("#x_err"), e.message); }
  };
}

function exitReturnModal(x, onDone) {
  const now = isoDate(new Date());
  const bg = modalShell(`<h2>${esc(t("exit_return"))}</h2>
    <p style="margin:-.5rem 0 .6rem"><strong>${esc(x.full_name_en || x.full_name_si || "—")}</strong></p>
    <p class="muted">${esc(t("exit_return_help"))}</p><div id="xr_err"></div>
    <div class="field"><label>${esc(t("exit_return_date"))} *</label><input id="xr_date" type="date" min="${esc(x.exit_date)}" max="${now}" value="${now}"></div>
    <div class="row-actions"><button class="btn sec" id="xr_cancel">${esc(t("cancel"))}</button><button class="btn" id="xr_save">${esc(t("save"))}</button></div>`);
  bg.querySelector("#xr_cancel").onclick = () => bg.remove();
  bg.onclick = e => { if (e.target === bg) bg.remove(); };
  bg.querySelector("#xr_save").onclick = async () => {
    try {
      await api("POST", "/api/exits/" + x.exit_id + "/return", { return_date: bg.querySelector("#xr_date").value });
      bg.remove(); toast(t("saved")); onDone();
    } catch (e) { showErr(bg.querySelector("#xr_err"), e.message); }
  };
}

function renderExits() {
  const view = document.getElementById("view");
  applyExitPeriod();
  view.innerHTML = `
    <div class="card">
      <div class="section-sub"><h2>${esc(t("exits"))}</h2>
        <div><a class="btn sec sm" id="ex_csv">${esc(t("export_csv"))}</a>
        <a class="btn sec sm" id="ex_print" target="_blank" rel="noopener">${esc(t("print_register"))}</a></div></div>
      <p class="muted" style="margin-top:-.4rem">${esc(t("exits_help"))}</p>
      <div class="toolbar">
        <div class="field"><label>${esc(t("exit_period"))}</label><select id="ex_period">${EXIT_PERIODS.map(p => `<option value="${p}">${esc(t("period_" + p))}</option>`).join("")}</select></div>
        <div class="field"><label>${esc(t("from_date"))}</label><input id="ex_from" type="date"></div>
        <div class="field"><label>${esc(t("to_date"))}</label><input id="ex_to" type="date"></div>
        <div class="field"><label>${esc(t("exit_reason"))}</label><select id="ex_reason">
          <option value="">${esc(t("all"))}</option>${options("exit_reason", exitFilter.reason, false)}</select></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="ex_q" value="${esc(exitFilter.q)}" placeholder="${esc(t("search_ph"))}"></div>
      </div>
      <div id="exitList"></div>
    </div>`;
  const $ = s => view.querySelector(s);
  const reload = () => {
    $("#ex_period").value = exitFilter.period; $("#ex_from").value = exitFilter.from; $("#ex_to").value = exitFilter.to;
    loadExits(view);
  };
  $("#ex_period").onchange = e => { exitFilter.period = e.target.value; applyExitPeriod(); reload(); };
  for (const k of ["from", "to"]) $("#ex_" + k).onchange = e => { exitFilter[k] = e.target.value; exitFilter.period = "custom"; reload(); };
  $("#ex_reason").onchange = e => { exitFilter.reason = e.target.value; reload(); };
  let deb;
  $("#ex_q").oninput = e => { exitFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(() => loadExits(view), 250); };
  reload();
}

async function loadExits(view) {
  const el = view.querySelector("#exitList");
  if (!el) return;
  const qs = new URLSearchParams();
  for (const k of ["reason", "from", "to", "q"]) if (exitFilter[k]) qs.set(k, exitFilter[k]);
  const out = new URLSearchParams(qs); out.set("lang", state.lang);
  view.querySelector("#ex_csv").href = "/export/exits.csv?" + out;
  view.querySelector("#ex_print").href = "/report/exits?" + out;
  let res;
  try { res = await api("GET", "/api/exits?" + qs); } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
  if (!res.rows.length) { el.innerHTML = `<div class="empty">${esc(t("exit_none"))}</div>`; return; }
  const sex = c => `${lookupName("gender", "male")}: ${c.male} · ${lookupName("gender", "female")}: ${c.female}`;
  el.innerHTML = `<div class="exit-stats">${res.summary.map(c => `<div class="stat"><div class="n">${c.total}</div>
      <div class="l">${esc(c.reason ? lookupName("exit_reason", c.reason) : t("total"))}</div><div class="muted">${esc(sex(c))}</div></div>`).join("")}</div>
    ${res.total > res.rows.length ? `<p class="muted">${esc(t("showing_first").replace("{n}", res.rows.length).replace("{total}", res.total))}</p>` : ""}
    <div class="table-wrap"><table><thead><tr><th>${esc(t("date"))}</th><th>${esc(t("full_name"))}</th><th>${esc(t("exit_age"))}</th>
      <th>${esc(t("exit_reason"))}</th><th>${esc(t("household_number"))}</th><th></th></tr></thead>
    <tbody>${res.rows.map(x => `<tr>
        <td style="white-space:nowrap">${esc(x.exit_date)}</td>
        <td><strong>${esc(x.full_name_en || x.full_name_si) || "—"}</strong>${x.nic ? `<div class="muted">${esc(t("nic"))}: ${esc(x.nic)}</div>` : ""}</td>
        <td>${x.age != null ? esc(x.age) : "—"}</td>
        <td>${exitReasonHTML(x)}${x.return_date ? `<div class="muted">↩ ${esc(t("exit_return"))}: ${esc(x.return_date)}</div>` : ""}</td>
        <td><a href="#" data-hh="${esc(x.household_id)}" title="${esc(t("exit_open_household"))}">${esc(x.household_number || t("exit_open_household"))}</a></td>
        <td class="row-btns">${exitButtonsHTML(x)}</td></tr>`).join("")}</tbody></table></div>`;
  wireExitButtons(el, res.rows, () => loadExits(view));
  el.querySelectorAll("[data-hh]").forEach(a => a.onclick = e => { e.preventDefault(); state.view = { name: "household", id: a.dataset.hh }; renderCurrent(); });
}

// ---------- document reports ----------
// The register of certificates / applications the officer issues or certifies
// (character certificates, residence certificates, NIC applications...), with
// pictures of the document, the requester and their ID card.
const docFilter = { type: "", status: "", from: "", to: "", q: "" };
const DOC_STATUSES = ["pending", "issued", "forwarded", "rejected"];
const DOC_PHOTO_KINDS = ["document", "requester", "id_card", "other"];
const docStatusBadge = { pending: "warn", issued: "resolved", forwarded: "acknowledged", rejected: "error" };

function docTypeLabel(d) {
  const name = lookupName("document_type", d.doc_type);
  if (d.doc_type === "other" && d.doc_type_other) return d.doc_type_other;
  return d.doc_type_other ? name + " — " + d.doc_type_other : name;
}
function docQuery() {
  const qs = new URLSearchParams();
  for (const k of ["type", "status", "from", "to", "q"]) if (docFilter[k]) qs.set(k, docFilter[k]);
  return qs;
}

async function renderDocuments() {
  const view = document.getElementById("view");
  view.innerHTML = `
    <div class="card">
      <div class="section-sub"><h2>${esc(t("document_reports"))}</h2>
        <div><a class="btn sec sm" id="doc_print" target="_blank" rel="noopener">${esc(t("print_register"))}</a>
        <button class="btn sm" id="doc_add">+ ${esc(t("add_document_report"))}</button></div></div>
      <p class="muted" style="margin-top:-.4rem">${esc(t("document_reports_help"))}</p>
      <div class="toolbar">
        <div class="field"><label>${esc(t("document_type"))}</label><select id="doc_type">
          <option value="">${esc(t("all"))}</option>${(state.lookups.document_type || []).map(o => `<option value="${esc(o.code)}" ${docFilter.type === o.code ? "selected" : ""}>${esc(o.name)}</option>`).join("")}</select></div>
        <div class="field"><label>${esc(t("status"))}</label><select id="doc_status">
          <option value="">${esc(t("all"))}</option>${DOC_STATUSES.map(st => `<option value="${st}" ${docFilter.status === st ? "selected" : ""}>${esc(t("doc_status_" + st))}</option>`).join("")}</select></div>
        <div class="field"><label>${esc(t("from_date"))}</label><input id="doc_from" type="date" value="${esc(docFilter.from)}"></div>
        <div class="field"><label>${esc(t("to_date"))}</label><input id="doc_to" type="date" value="${esc(docFilter.to)}"></div>
        <div class="field grow"><label>${esc(t("search"))}</label><input id="doc_q" value="${esc(docFilter.q)}" placeholder="${esc(t("full_name"))}, ${esc(t("nic"))}, ${esc(t("reference_no"))}"></div>
      </div>
      <div id="docList"></div>
    </div>`;
  const reload = () => loadDocuments(view);
  view.querySelector("#doc_type").onchange = e => { docFilter.type = e.target.value; reload(); };
  view.querySelector("#doc_status").onchange = e => { docFilter.status = e.target.value; reload(); };
  view.querySelector("#doc_from").onchange = e => { docFilter.from = e.target.value; reload(); };
  view.querySelector("#doc_to").onchange = e => { docFilter.to = e.target.value; reload(); };
  let deb;
  view.querySelector("#doc_q").oninput = e => { docFilter.q = e.target.value; clearTimeout(deb); deb = setTimeout(reload, 250); };
  view.querySelector("#doc_add").onclick = () => documentModal(null);
  reload();
}

async function loadDocuments(view) {
  const el = view.querySelector("#docList");
  if (!el) return;
  const qs = docQuery();
  const pr = view.querySelector("#doc_print");
  if (pr) { const q2 = new URLSearchParams(qs); q2.set("lang", state.lang); pr.href = "/report/documents?" + q2.toString(); }
  const rows = await api("GET", "/api/documents?" + qs.toString()).catch(() => []);
  el.innerHTML = `<table><thead><tr>
      <th>${esc(t("request_date"))}</th><th>${esc(t("document_type"))}</th><th>${esc(t("reference_no"))}</th>
      <th>${esc(t("requester"))}</th><th>${esc(t("status"))}</th><th>${esc(t("doc_photos"))}</th><th></th></tr></thead>
    <tbody>${rows.length ? rows.map(d => `<tr>
        <td>${esc(d.request_date) || "—"}${d.issue_date ? `<div class="muted">${esc(t("issue_date"))}: ${esc(d.issue_date)}</div>` : ""}</td>
        <td><strong>${esc(docTypeLabel(d))}</strong>${d.purpose ? `<div class="muted">${esc(d.purpose)}</div>` : ""}</td>
        <td>${esc(d.reference_no) || "—"}</td>
        <td>${esc(d.requester_name) || "—"}${d.requester_nic ? `<div class="muted">${esc(t("nic"))}: ${esc(d.requester_nic)}</div>` : ""}</td>
        <td><span class="badge badge-${docStatusBadge[d.status] || "info"}">${esc(t("doc_status_" + d.status))}</span></td>
        <td>${d.photo_count ? `📷 ${esc(d.photo_count)}` : "—"}</td>
        <td style="text-align:right;white-space:nowrap">
          <a class="btn sec sm" href="/report/document/${esc(d.id)}?lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("print_report"))}</a>
          <button class="btn sec sm" data-edit="${esc(d.id)}">${esc(t("edit"))}</button>
          <button class="btn danger sm" data-del="${esc(d.id)}">${esc(t("delete"))}</button></td></tr>`).join("")
      : `<tr><td colspan="7" class="empty">${esc(t("no_documents"))}</td></tr>`}</tbody></table>`;
  el.querySelectorAll("[data-edit]").forEach(b => b.onclick = async () => {
    try { documentModal(await api("GET", "/api/documents/" + b.dataset.edit)); } catch (e) { toast(e.message); }
  });
  el.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => {
    if (!confirm(t("confirm_delete"))) return;
    await api("DELETE", "/api/documents/" + b.dataset.del); loadDocuments(view);
  });
}

// documentModal adds or edits a record. Pictures picked here (and pictures
// removed) are only applied on Save, so Cancel leaves the record untouched.
function documentModal(d) {
  d = d || {};
  const isNew = !d.id;
  let recId = d.id || "";
  const today = new Date().toISOString().slice(0, 10);
  let linkedMember = d.requester_member_id ? { id: d.requester_member_id, name: d.requester_name, nic: d.requester_nic } : null;
  const existing = (d.photos || []).slice();
  const removed = new Set();
  const pending = []; // {file, kind, url}
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal wide">
    <h2>${esc(isNew ? t("add_document_report") : t("edit"))}</h2>
    <h3 class="doc-sec">${esc(t("document_details"))}</h3>
    <div class="grid g2">
      <div class="field"><label>${esc(t("document_type"))} *</label><select id="dm_type">${options("document_type", d.doc_type, true)}</select></div>
      <div class="field" id="dm_other_wrap"><label>${esc(t("doc_type_other"))}</label><input id="dm_other" value="${esc(d.doc_type_other)}"></div>
      <div class="field"><label>${esc(t("reference_no"))}</label><input id="dm_ref" value="${esc(d.reference_no)}"></div>
      <div class="field"><label>${esc(t("status"))}</label><select id="dm_status">${DOC_STATUSES.map(st => `<option value="${st}" ${(d.status || "pending") === st ? "selected" : ""}>${esc(t("doc_status_" + st))}</option>`).join("")}</select></div>
      <div class="field"><label>${esc(t("request_date"))}</label><input id="dm_req" type="date" value="${esc(d.request_date || today)}"></div>
      <div class="field"><label>${esc(t("issue_date"))}</label><input id="dm_iss" type="date" value="${esc(d.issue_date)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("purpose"))}</label><input id="dm_purpose" value="${esc(d.purpose)}"></div>
    </div>
    <h3 class="doc-sec">${esc(t("requester"))}</h3>
    <div class="field doc-req-search"><label>${esc(t("requester_search"))}</label><input id="dm_find" autocomplete="off"><div class="doc-req-results" id="dm_results"></div></div>
    <div id="dm_linked"></div>
    <p class="muted" style="margin:.2rem 0 .6rem">${esc(t("requester_manual_hint"))}</p>
    <div class="grid g2">
      <div class="field"><label>${esc(t("full_name"))}</label><input id="dm_name" value="${esc(d.requester_name)}"></div>
      <div class="field"><label>${esc(t("nic"))}</label><input id="dm_nic" value="${esc(d.requester_nic)}"></div>
      <div class="field"><label>${esc(t("address"))}</label><input id="dm_addr" value="${esc(d.requester_address)}"></div>
      <div class="field"><label>${esc(t("phone_mobile"))}</label><input id="dm_phone" value="${esc(d.requester_phone)}"></div>
      <div class="field" style="grid-column:1/-1"><label>${esc(t("note"))}</label><textarea id="dm_note" rows="2">${esc(d.note)}</textarea></div>
    </div>
    <h3 class="doc-sec">${esc(t("doc_photos"))}</h3>
    <div class="doc-photo-add">
      <div class="field"><label>${esc(t("picture_type"))}</label><select id="dm_kind">${DOC_PHOTO_KINDS.map(k => `<option value="${k}">${esc(t("photo_kind_" + k))}</option>`).join("")}</select></div>
      <label class="btn sec sm">+ ${esc(t("add_pictures"))}<input type="file" id="dm_files" accept="image/jpeg,image/png,image/webp" multiple hidden></label>
      <span class="muted">${esc(t("doc_photo_hint"))}</span>
    </div>
    <div class="doc-photos" id="dm_photos"></div>
    <div class="row-actions"><button class="btn sec" id="dm_cancel">${esc(t("cancel"))}</button><button class="btn" id="dm_save">${esc(t("save"))}</button></div></div>`;
  document.body.appendChild(bg);
  const $ = s => bg.querySelector(s);
  const close = () => { pending.forEach(p => URL.revokeObjectURL(p.url)); bg.remove(); };
  $("#dm_cancel").onclick = close;
  bg.onclick = e => { if (e.target === bg) close(); };

  const syncOther = () => { $("#dm_other_wrap").style.visibility = $("#dm_type").value ? "" : "hidden"; };
  $("#dm_type").onchange = syncOther; syncOther();

  // requester: link a member of the division, or type details by hand
  const drawLinked = () => {
    $("#dm_linked").innerHTML = linkedMember ? `<div class="doc-linked">✓ ${esc(t("requester_linked"))}: <strong>${esc(linkedMember.name || "")}</strong>
      ${linkedMember.nic ? `· ${esc(linkedMember.nic)}` : ""} <button type="button" class="btn sec sm" id="dm_unlink">${esc(t("unlink"))}</button></div>` : "";
    const u = $("#dm_unlink");
    if (u) u.onclick = () => { linkedMember = null; drawLinked(); };
  };
  drawLinked();
  let deb;
  $("#dm_find").oninput = e => {
    clearTimeout(deb);
    const q = e.target.value.trim();
    deb = setTimeout(async () => {
      const box = $("#dm_results");
      if (q.length < 2) { box.innerHTML = ""; return; }
      const rows = await api("GET", "/api/document-requesters?q=" + encodeURIComponent(q)).catch(() => []);
      box.innerHTML = rows.length ? rows.map(m => `<button type="button" data-id="${esc(m.id)}">
          <strong>${esc(m.full_name_en || m.full_name_si || "—")}</strong>
          <span class="muted">${m.nic ? esc(m.nic) + " · " : ""}${esc(t("household_number"))} ${esc(m.household_number || "—")}</span></button>`).join("")
        : `<div class="muted" style="padding:.4rem .6rem">—</div>`;
      box.querySelectorAll("[data-id]").forEach(b => b.onclick = () => {
        const m = rows.find(x => x.id === b.dataset.id);
        const name = m.full_name_en || m.full_name_si || "";
        linkedMember = { id: m.id, name, nic: m.nic };
        $("#dm_name").value = name;
        $("#dm_nic").value = m.nic || "";
        if (m.address) $("#dm_addr").value = m.address;
        if (m.phone) $("#dm_phone").value = m.phone;
        box.innerHTML = ""; $("#dm_find").value = "";
        drawLinked();
      });
    }, 250);
  };

  // pictures
  const drawPhotos = () => {
    const kept = existing.filter(p => !removed.has(p.id));
    // a new (not yet saved) picture can still change what it shows
    const tile = (src, kind, attr, extra, pendingIdx) => `<figure class="doc-photo${pendingIdx !== undefined ? " pending" : ""}"><a href="${src}" target="_blank" rel="noopener"><img src="${src}" alt=""></a>
      <figcaption>${pendingIdx !== undefined
        ? `<select data-kind="${pendingIdx}" title="${esc(t("photo_pending"))}">${DOC_PHOTO_KINDS.map(k => `<option value="${k}" ${k === kind ? "selected" : ""}>${esc(t("photo_kind_" + k))}</option>`).join("")}</select>`
        : `<span>${esc(t("photo_kind_" + kind))}${extra || ""}</span>`}<button type="button" class="btn danger sm" ${attr}>✕</button></figcaption></figure>`;
    $("#dm_photos").innerHTML = kept.map(p => tile("/api/document-photos/" + encodeURIComponent(p.id), p.kind, `data-rm="${esc(p.id)}"`)).join("")
      + pending.map((p, i) => tile(p.url, p.kind, `data-rmp="${i}"`, "", i)).join("")
      || `<p class="muted">${esc(t("no_photo"))}</p>`;
    $("#dm_photos").querySelectorAll("[data-kind]").forEach(sel => sel.onchange = () => { pending[Number(sel.dataset.kind)].kind = sel.value; });
    $("#dm_photos").querySelectorAll("[data-rm]").forEach(b => b.onclick = () => { removed.add(b.dataset.rm); drawPhotos(); });
    $("#dm_photos").querySelectorAll("[data-rmp]").forEach(b => b.onclick = () => {
      const [p] = pending.splice(Number(b.dataset.rmp), 1); URL.revokeObjectURL(p.url); drawPhotos();
    });
  };
  drawPhotos();
  $("#dm_files").onchange = e => {
    for (const f of e.target.files) {
      if (f.size > 5 * 1024 * 1024) { toast(t("photo_too_large") + ": " + f.name); continue; }
      pending.push({ file: f, kind: $("#dm_kind").value, url: URL.createObjectURL(f) });
    }
    e.target.value = "";
    drawPhotos();
  };

  $("#dm_save").onclick = async () => {
    const q = s => $(s).value.trim();
    const payload = {
      doc_type: q("#dm_type"), doc_type_other: q("#dm_other"), reference_no: q("#dm_ref"), status: q("#dm_status"),
      request_date: q("#dm_req"), issue_date: q("#dm_iss"), purpose: q("#dm_purpose"),
      requester_member_id: linkedMember ? linkedMember.id : "",
      requester_name: q("#dm_name"), requester_nic: q("#dm_nic"), requester_address: q("#dm_addr"),
      requester_phone: q("#dm_phone"), note: q("#dm_note"),
    };
    if (!payload.doc_type) return toast(t("doc_need_type"));
    if (!payload.requester_name && !payload.requester_nic && !linkedMember) return toast(t("doc_need_requester"));
    const btn = $("#dm_save"); btn.disabled = true;
    try {
      // recId survives a failed picture upload, so pressing Save again updates
      // the record that was just created instead of adding a second one
      if (!recId) { payload.gn_division_id = state.activeDivision; recId = (await api("POST", "/api/documents", payload)).id; }
      else await api("PUT", "/api/documents/" + recId, payload);
      for (const pid of Array.from(removed)) { await api("DELETE", "/api/document-photos/" + pid); removed.delete(pid); existing.splice(existing.findIndex(p => p.id === pid), 1); }
      while (pending.length) {
        const p = pending[0];
        const fd = new FormData(); fd.append("photo", p.file); fd.append("kind", p.kind);
        const res = await fetch("/api/documents/" + recId + "/photos", { method: "POST", body: fd });
        if (!res.ok) { const e = await res.json().catch(() => ({})); throw new Error(p.file.name + ": " + (e.error || t("photo_upload_failed"))); }
        existing.push({ id: (await res.json()).id, kind: p.kind });
        pending.shift(); URL.revokeObjectURL(p.url);
      }
      close(); loadDocuments(document.getElementById("view")); toast(t("saved"));
    } catch (e) {
      toast(e.message); btn.disabled = false; drawPhotos();
      loadDocuments(document.getElementById("view"));
    }
  };
}

boot();

// ---------- officer account, password recovery, handover, restore ----------
// officers.go / restore.go. The records belong to the GN division: a handover
// moves divisions to the next officer and gives them their own login.

function modalShell(html, cls) {
  const bg = document.createElement("div");
  bg.className = "modal-bg";
  bg.innerHTML = `<div class="modal ${cls || ""}">${html}</div>`;
  document.body.appendChild(bg);
  return bg;
}
function showErr(el, msg) { el.innerHTML = msg ? `<div class="err">${esc(msg)}</div>` : ""; if (msg) el.scrollIntoView({ behavior: "smooth", block: "center" }); }

// shows a recovery key once, to write down or print and hand to the DS office
function recoveryKeyModal(username, key, onClose) {
  const bg = modalShell(`
    <h2>${esc(t("recovery_key"))}</h2>
    <p class="muted">${esc(t("recovery_key_show_help"))}</p>
    <div class="key-box"><div><small class="muted">${esc(t("username"))}</small><br><strong>${esc(username)}</strong></div>
      <div><small class="muted">${esc(t("recovery_key"))}</small><br><code class="key">${esc(key)}</code></div></div>
    <p class="muted" style="font-size:.85rem">${esc(t("recovery_key_once"))}</p>
    <div class="row-actions"><button class="btn sec" id="rk_copy">${esc(t("copy"))}</button>
      <button class="btn sec" id="rk_print">${esc(t("print_report"))}</button>
      <button class="btn" id="rk_done">${esc(t("recovery_key_written"))}</button></div>`);
  bg.querySelector("#rk_copy").onclick = async () => toast((await copyText(username + "  " + key)) ? t("issue_copied") : t("issue_copy_failed"));
  bg.querySelector("#rk_print").onclick = () => {
    const w = window.open("", "_blank");
    if (!w) return;
    w.document.write(`<!doctype html><meta charset="utf-8"><title>${esc(t("recovery_key"))}</title>
      <body style="font-family:system-ui,'Noto Sans Sinhala','Noto Sans Tamil',sans-serif;padding:40px">
      <h2>eGNnet · ${esc(t("recovery_key"))}</h2><p>${esc(t("recovery_key_show_help"))}</p>
      <p>${esc(t("username"))}: <b>${esc(username)}</b></p><p style="font-size:1.6rem;font-family:monospace;letter-spacing:.1em">${esc(key)}</p>
      <p>${esc(t("date"))}: ${new Date().toISOString().slice(0, 10)}</p><script>window.print()<\/script></body>`);
    w.document.close();
  };
  bg.querySelector("#rk_done").onclick = () => { bg.remove(); if (onClose) onClose(); };
}

// "Forgot password?" on the sign-in screen
function passwordResetModal() {
  const bg = modalShell(`
    <h2>${esc(t("forgot_password"))}</h2>
    <p class="muted">${esc(t("forgot_password_help"))}</p>
    <div id="pr_err"></div>
    <div class="field"><label>${esc(t("username"))}</label><input id="pr_user" autocomplete="username"></div>
    <div class="field"><label>${esc(t("recovery_key"))}</label><input id="pr_key" placeholder="XXXX-XXXX-XXXX-XXXX" autocomplete="off"></div>
    <div class="grid g2">
      <div class="field"><label>${esc(t("new_password"))}</label><input id="pr_p1" type="password" autocomplete="new-password"></div>
      <div class="field"><label>${esc(t("confirm_password"))}</label><input id="pr_p2" type="password" autocomplete="new-password"></div></div>
    <div class="row-actions"><button class="btn sec" id="pr_cancel">${esc(t("cancel"))}</button><button class="btn" id="pr_go">${esc(t("reset_password"))}</button></div>`);
  const v = s => bg.querySelector(s).value;
  bg.querySelector("#pr_cancel").onclick = () => bg.remove();
  bg.querySelector("#pr_go").onclick = async () => {
    const err = bg.querySelector("#pr_err");
    if (v("#pr_p1") !== v("#pr_p2")) return showErr(err, t("passwords_dont_match"));
    try {
      await api("POST", "/api/password-reset", { username: v("#pr_user").trim(), recovery_key: v("#pr_key"), new_password: v("#pr_p1") });
      bg.remove();
      toast(t("password_reset_done"));
    } catch (e) { showErr(err, e.message); }
  };
}

// uploads a backup .zip; adminPassword set = restore from Settings (replaces data)
async function uploadRestore(file, adminPassword) {
  const headers = { "Content-Type": "application/zip" };
  if (adminPassword !== undefined) headers["X-Confirm-Password"] = adminPassword;
  const res = await fetch(adminPassword !== undefined ? "/api/admin/restore" : "/api/restore", { method: "POST", headers, body: file });
  let data = null;
  try { data = await res.json(); } catch (e) {}
  if (!res.ok) throw new Error((data && data.error) || res.statusText);
  return data;
}

// restore dialog: on the first-run screen (fresh PC) or in Settings → Backups
function restoreModal(fromSettings) {
  const bg = modalShell(`
    <h2>${esc(t("restore_backup"))}</h2>
    <p class="muted">${esc(t(fromSettings ? "restore_settings_help" : "restore_setup_help"))}</p>
    ${fromSettings ? `<div class="err" style="background:#fff4e5;color:#8a4b00">${esc(t("restore_settings_warning"))}</div>` : ""}
    <div id="rs_err"></div>
    <div class="field"><label>${esc(t("restore_file"))}</label><input id="rs_file" type="file" accept=".zip,application/zip"></div>
    ${fromSettings ? `<div class="field"><label>${esc(t("your_password"))}</label><input id="rs_pass" type="password" autocomplete="current-password"></div>` : ""}
    <p class="muted" id="rs_busy" style="display:none">${esc(t("restore_running"))}</p>
    <div class="row-actions"><button class="btn sec" id="rs_cancel">${esc(t("cancel"))}</button><button class="btn" id="rs_go">${esc(t("restore_backup"))}</button></div>`);
  bg.querySelector("#rs_cancel").onclick = () => bg.remove();
  bg.querySelector("#rs_go").onclick = async () => {
    const err = bg.querySelector("#rs_err");
    const file = bg.querySelector("#rs_file").files[0];
    if (!file) return showErr(err, t("restore_pick_file"));
    if (fromSettings && !confirm(t("restore_confirm"))) return;
    const go = bg.querySelector("#rs_go");
    go.disabled = true; bg.querySelector("#rs_busy").style.display = "";
    try {
      const r = await uploadRestore(file, fromSettings ? bg.querySelector("#rs_pass").value : undefined);
      bg.remove();
      alert(t("restore_done").replace("{n}", r.households));
      location.reload();
    } catch (e) { go.disabled = false; bg.querySelector("#rs_busy").style.display = "none"; showErr(err, e.message); }
  };
}

// Settings → Officer and sign-in
async function renderOfficerCard(view) {
  const el = view.querySelector("#officerCard");
  if (!el) return;
  let me;
  try { me = await api("GET", "/api/officer/me"); } catch (e) { el.innerHTML = ""; return; }
  el.innerHTML = `
    <h2>${esc(t("officer_signin"))}</h2>
    <p class="muted">${esc(t("officer_signin_help"))}</p>
    <div id="of_err"></div>
    <div class="grid g2">
      <div class="field"><label>${esc(t("officer_name"))} *</label><input id="of_name" value="${esc(me.full_name)}"></div>
      <div class="field"><label>${esc(t("nic"))}</label><input id="of_nic" value="${esc(me.nic)}"></div>
      <div class="field"><label>${esc(t("contact"))}</label><input id="of_contact" value="${esc(me.contact)}"></div>
      <div class="field"><label>${esc(t("email"))}</label><input id="of_email" value="${esc(me.email)}"></div>
    </div>
    <div class="row-actions" style="justify-content:flex-start"><button class="btn" id="of_save">${esc(t("save"))}</button></div>
    <h3>${esc(t("change_password"))}</h3>
    <div class="grid g3">
      <div class="field"><label>${esc(t("current_password"))}</label><input id="pw_cur" type="password" autocomplete="current-password"></div>
      <div class="field"><label>${esc(t("new_password"))}</label><input id="pw_new" type="password" autocomplete="new-password"></div>
      <div class="field"><label>${esc(t("confirm_password"))}</label><input id="pw_new2" type="password" autocomplete="new-password"></div>
    </div>
    <div class="row-actions" style="justify-content:flex-start"><button class="btn sec" id="pw_save">${esc(t("change_password"))}</button>
      ${me.password_changed_at ? `<span class="muted" style="align-self:center">${esc(t("password_changed_on"))} ${esc(fmtTime(me.password_changed_at).slice(0, 10))}</span>` : ""}</div>
    <h3>${esc(t("recovery_key"))}</h3>
    <p class="muted">${esc(t("recovery_key_help"))}</p>
    <p>${me.has_recovery_key
      ? `<span class="badge badge-info">${esc(t("recovery_key_set"))}</span> <span class="muted">${esc(fmtTime(me.recovery_created_at).slice(0, 10))}</span>`
      : `<span class="badge badge-warn">${esc(t("recovery_key_none"))}</span>`}</p>
    <div class="row-actions" style="justify-content:flex-start"><button class="btn sec" id="rk_new">${esc(t(me.has_recovery_key ? "recovery_key_replace" : "recovery_key_create"))}</button></div>`;
  const v = s => el.querySelector(s).value;
  const err = el.querySelector("#of_err");
  el.querySelector("#of_save").onclick = async () => {
    try {
      await api("PUT", "/api/officer/me", { full_name: v("#of_name").trim(), nic: v("#of_nic"), contact: v("#of_contact"), email: v("#of_email") });
      state.me = await api("GET", "/api/me");
      toast(t("saved"));
      renderApp();
    } catch (e) { showErr(err, e.message); }
  };
  el.querySelector("#pw_save").onclick = async () => {
    if (v("#pw_new") !== v("#pw_new2")) return showErr(err, t("passwords_dont_match"));
    try {
      await api("POST", "/api/account/password", { current_password: v("#pw_cur"), new_password: v("#pw_new") });
      toast(t("password_changed"));
      renderOfficerCard(view);
    } catch (e) { showErr(err, e.message); }
  };
  el.querySelector("#rk_new").onclick = () => recoveryKeyCreateModal(me.has_recovery_key, () => renderOfficerCard(view));
}

// asks for the password, creates the recovery key and shows it once
function recoveryKeyCreateModal(replacing, onDone) {
  const bg = modalShell(`
    <h2>${esc(t(replacing ? "recovery_key_replace" : "recovery_key_create"))}</h2>
    <p class="muted">${esc(t(replacing ? "recovery_key_replace_help" : "recovery_key_help"))}</p>
    <div id="rkp_err"></div>
    <div class="field"><label>${esc(t("your_password"))}</label><input id="rkp_pass" type="password" autocomplete="current-password"></div>
    <div class="row-actions"><button class="btn sec" id="rkp_cancel">${esc(t("cancel"))}</button><button class="btn" id="rkp_go">${esc(t("recovery_key_create"))}</button></div>`);
  bg.querySelector("#rkp_cancel").onclick = () => bg.remove();
  bg.querySelector("#rkp_go").onclick = async () => {
    try {
      const r = await api("POST", "/api/account/recovery-key", { password: bg.querySelector("#rkp_pass").value });
      bg.remove();
      if (state.me) state.me.has_recovery_key = true;
      renderKeyBanner();
      recoveryKeyModal(r.username, r.recovery_key, onDone);
    } catch (e) { showErr(bg.querySelector("#rkp_err"), e.message); }
  };
}

// Reminder on every screen until the officer has a recovery key: without one,
// a forgotten password cannot be reset. "Later" hides it until next sign-in.
let keyBannerHidden = false;
function renderKeyBanner() {
  const el = document.getElementById("keyBanner");
  if (!el) return;
  if (!state.me || state.me.has_recovery_key || keyBannerHidden) { el.innerHTML = ""; return; }
  el.innerHTML = `<div class="update-banner key-banner">
    <span class="update-icon">!</span>
    <span class="update-msg"><strong>${esc(t("recovery_key_reminder_title"))}</strong> ${esc(t("recovery_key_reminder"))}</span>
    <button class="btn sm" id="kb_create">${esc(t("recovery_key_create"))}</button>
    <button class="btn sec sm" id="kb_later">${esc(t("update_later"))}</button></div>`;
  el.querySelector("#kb_create").onclick = () => recoveryKeyCreateModal(false, () => { if (state.view.name === "settings") renderSettings(); });
  el.querySelector("#kb_later").onclick = () => { keyBannerHidden = true; renderKeyBanner(); };
}

const HANDOVER_REASONS = ["retirement", "transfer", "promotion", "leave", "other"];
const HANDOVER_OUT_ACKS = ["out_records", "out_assets", "out_pending", "out_access"];
const HANDOVER_IN_ACKS = ["in_records", "in_assets", "in_pending", "in_responsibility"];

// Settings → Officer handover: start a handover, see who held each division, and past handovers
async function renderHandoverCard(view) {
  const el = view.querySelector("#handoverCard");
  if (!el) return;
  const [hist, reg] = await Promise.all([
    api("GET", "/api/handover/history").catch(() => []),
    api("GET", "/api/handover/register").catch(() => []),
  ]);
  const day = s => (s || "").slice(0, 10);
  const divName = r => (r.gn_no ? r.gn_no + " · " : "") + (r["name_" + state.lang] || r.name_en);
  el.innerHTML = `
    <div class="section-sub"><h2>${esc(t("officer_handover"))}</h2><button class="btn" id="ho_start">${esc(t("handover_start"))}</button></div>
    <p class="muted">${esc(t("officer_handover_help"))}</p>
    <h3>${esc(t("handover_register"))}</h3>
    <table><thead><tr><th>${esc(t("date"))}</th><th>${esc(t("handover_outgoing"))} → ${esc(t("handover_incoming"))}</th>
      <th>${esc(t("handover_reason"))}</th><th>${esc(t("handover_divisions"))}</th><th></th></tr></thead>
    <tbody>${reg.length ? reg.map(h => `<tr>
      <td style="white-space:nowrap">${esc(h.handover_date)}</td><td>${esc(h.from_officer)} → <strong>${esc(h.to_officer)}</strong></td>
      <td>${esc(t("handover_reason_" + h.reason))}${h.reason_detail ? `<br><small class="muted">${esc(h.reason_detail)}</small>` : ""}</td>
      <td>${esc(h.division_names)}</td>
      <td style="text-align:right;white-space:nowrap"><a class="btn sec sm" href="/report/handover/${esc(h.id)}?lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("print_report"))}</a></td></tr>`).join("")
      : `<tr><td colspan="5" class="empty">${esc(t("handover_none"))}</td></tr>`}</tbody></table>
    <h3>${esc(t("posting_history"))}</h3>
    <table><thead><tr><th>${esc(t("gn_division"))}</th><th>${esc(t("officer"))}</th><th>${esc(t("from_date"))}</th><th>${esc(t("to_date"))}</th></tr></thead>
    <tbody>${hist.map(r => `<tr><td>${esc(divName(r))}</td><td>${esc(r.full_name)}</td><td>${esc(day(r.start_date))}</td>
      <td>${r.is_current ? `<span class="badge badge-info">${esc(t("current"))}</span>` : esc(day(r.end_date))}</td></tr>`).join("")}</tbody></table>`;
  el.querySelector("#ho_start").onclick = () => handoverModal(view);
}

async function handoverModal(view) {
  const others = await api("GET", "/api/handover/officers").catch(() => []);
  const today = new Date(Date.now() - new Date().getTimezoneOffset() * 60000).toISOString().slice(0, 10);
  const ack = (code, group) => `<label class="check"><input type="checkbox" data-ack="${group}" value="${code}"> ${esc(t("handover_ack_" + code))}</label>`;
  const bg = modalShell(`
    <h2>${esc(t("officer_handover"))}</h2>
    <p class="muted">${esc(t("handover_intro"))}</p>
    <div id="ho_err"></div>
    <h3>1. ${esc(t("handover_step_divisions"))}</h3>
    ${state.myDivisions.map(d => `<label class="check"><input type="checkbox" class="ho-div" value="${esc(d.id)}" checked> ${esc(divLabel(d))}</label>`).join("")}
    <p class="muted" id="ho_all_note" style="font-size:.85rem">${esc(t("handover_all_note"))}</p>
    <h3>2. ${esc(t("handover_step_reason"))}</h3>
    <div class="grid g3">
      <div class="field"><label>${esc(t("handover_date"))} *</label><input id="ho_date" type="date" value="${today}" max="${today}"></div>
      <div class="field"><label>${esc(t("handover_reason"))} *</label><select id="ho_reason"><option value="">${esc(t("none_selected"))}</option>
        ${HANDOVER_REASONS.map(r => `<option value="${r}">${esc(t("handover_reason_" + r))}</option>`).join("")}</select></div>
      <div class="field"><label>${esc(t("handover_reason_detail"))}</label><input id="ho_detail" placeholder="${esc(t("handover_reason_detail_ph"))}"></div>
    </div>
    <div class="field"><label>${esc(t("handover_note"))}</label><textarea id="ho_note" rows="3" placeholder="${esc(t("handover_note_ph"))}"></textarea></div>
    <h3>3. ${esc(t("handover_step_incoming"))}</h3>
    <div class="toolbar">
      <label class="check"><input type="radio" name="ho_kind" value="new" checked> ${esc(t("handover_new_officer"))}</label>
      ${others.length ? `<label class="check"><input type="radio" name="ho_kind" value="existing"> ${esc(t("handover_existing_officer"))}</label>` : ""}
    </div>
    <div id="ho_new">
      <div class="grid g2">
        <div class="field"><label>${esc(t("officer_name"))} *</label><input id="hn_name"></div>
        <div class="field"><label>${esc(t("nic"))}</label><input id="hn_nic"></div>
        <div class="field"><label>${esc(t("contact"))}</label><input id="hn_contact"></div>
        <div class="field"><label>${esc(t("email"))}</label><input id="hn_email"></div>
        <div class="field"><label>${esc(t("username"))} *</label><input id="hn_user" autocomplete="off"></div>
        <div class="field"><label>${esc(t("password"))} *</label><input id="hn_pass" type="password" autocomplete="new-password"></div>
        <div class="field"><label>${esc(t("confirm_password"))} *</label><input id="hn_pass2" type="password" autocomplete="new-password"></div>
      </div>
      <p class="muted" style="font-size:.85rem">${esc(t("handover_new_password_note"))}</p>
    </div>
    <div id="ho_exist" style="display:none">
      <div class="grid g2">
        <div class="field"><label>${esc(t("officer"))}</label><select id="he_user">
          ${others.map(o => `<option value="${esc(o.user_id)}">${esc(o.full_name)} (${esc(o.username)})${o.is_active ? "" : " · " + esc(t("login_off"))}</option>`).join("")}</select></div>
        <div class="field"><label>${esc(t("handover_incoming_password"))}</label><input id="he_pass" type="password" autocomplete="off"></div>
      </div>
    </div>
    <h3>4. ${esc(t("handover_outgoing_accepts"))}</h3>
    <p class="muted" style="font-size:.85rem"><strong>${esc(state.me.officer_name || state.me.username)}</strong></p>
    ${HANDOVER_OUT_ACKS.map(c => ack(c, "out")).join("")}
    <div class="field" style="margin-top:.6rem;max-width:320px"><label>${esc(t("your_password"))} *</label><input id="ho_pass" type="password" autocomplete="current-password"></div>
    <h3>5. ${esc(t("handover_incoming_accepts"))}</h3>
    <p class="muted" style="font-size:.85rem"><strong id="ho_in_name">—</strong></p>
    ${HANDOVER_IN_ACKS.map(c => ack(c, "in")).join("")}
    <div class="row-actions"><button class="btn sec" id="ho_cancel">${esc(t("cancel"))}</button><button class="btn" id="ho_go">${esc(t("handover_complete"))}</button></div>`, "wide");
  const q = s => bg.querySelector(s);
  const kind = () => (bg.querySelector('input[name="ho_kind"]:checked') || {}).value || "new";
  const inName = () => kind() === "new" ? q("#hn_name").value.trim() : (others.find(o => o.user_id === q("#he_user").value) || {}).full_name;
  const sync = () => {
    q("#ho_new").style.display = kind() === "new" ? "" : "none";
    q("#ho_exist").style.display = kind() === "new" ? "none" : "";
    q("#ho_in_name").textContent = inName() || "—";
    const n = bg.querySelectorAll(".ho-div:checked").length;
    q("#ho_all_note").style.display = n === state.myDivisions.length ? "" : "none";
  };
  bg.querySelectorAll('input[name="ho_kind"], .ho-div').forEach(i => i.onchange = sync);
  q("#hn_name").oninput = sync;
  if (q("#he_user")) q("#he_user").onchange = sync;
  sync();
  q("#ho_cancel").onclick = () => bg.remove();
  q("#ho_go").onclick = async () => {
    const err = q("#ho_err");
    const divs = [...bg.querySelectorAll(".ho-div:checked")].map(i => i.value);
    const acks = g => [...bg.querySelectorAll(`[data-ack="${g}"]:checked`)].map(i => i.value);
    if (!divs.length) return showErr(err, t("handover_pick_division"));
    if (!q("#ho_reason").value) return showErr(err, t("handover_pick_reason"));
    if (q("#ho_reason").value === "other" && !q("#ho_detail").value.trim()) return showErr(err, t("handover_describe_reason"));
    const body = {
      password: q("#ho_pass").value, division_ids: divs, handover_date: q("#ho_date").value,
      reason: q("#ho_reason").value, reason_detail: q("#ho_detail").value.trim(), note: q("#ho_note").value.trim(),
      outgoing_accepted: acks("out"), incoming_accepted: acks("in"),
    };
    if (kind() === "new") {
      if (q("#hn_pass").value !== q("#hn_pass2").value) return showErr(err, t("passwords_dont_match"));
      body.new_officer = { full_name: q("#hn_name").value.trim(), nic: q("#hn_nic").value.trim(), contact: q("#hn_contact").value.trim(),
        email: q("#hn_email").value.trim(), username: q("#hn_user").value.trim(), password: q("#hn_pass").value };
    } else {
      body.to_user_id = q("#he_user").value;
      body.to_user_password = q("#he_pass").value;
    }
    if (body.outgoing_accepted.length < HANDOVER_OUT_ACKS.length || body.incoming_accepted.length < HANDOVER_IN_ACKS.length)
      return showErr(err, t("handover_tick_all"));
    const all = divs.length === state.myDivisions.length;
    if (!confirm(t(all ? "handover_confirm_all" : "handover_confirm").replace("{name}", inName()))) return;
    try {
      const r = await api("POST", "/api/handover", body);
      bg.remove();
      handoverDoneModal(r);
    } catch (e) { showErr(err, e.message); }
  };
}

function handoverDoneModal(r) {
  const bg = modalShell(`
    <h2>${esc(t("handover_done"))}</h2>
    <p>${esc(t("handover_done_help").replace("{name}", r.to_officer).replace("{user}", r.to_username))}</p>
    ${r.recovery_key ? `<div class="key-box"><div><small class="muted">${esc(t("username"))}</small><br><strong>${esc(r.to_username)}</strong></div>
      <div><small class="muted">${esc(t("recovery_key"))}</small><br><code class="key">${esc(r.recovery_key)}</code></div></div>
      <p class="muted" style="font-size:.85rem">${esc(t("handover_recovery_note"))}</p>` : ""}
    ${r.signed_out ? `<p class="muted">${esc(t("handover_signed_out"))}</p>` : ""}
    <div class="row-actions"><a class="btn sec" href="${esc(r.print_url)}&lang=${esc(state.lang)}" target="_blank" rel="noopener">${esc(t("handover_print"))}</a>
      <button class="btn" id="hd_ok">${esc(t(r.signed_out ? "handover_go_signin" : "close"))}</button></div>`);
  bg.querySelector("#hd_ok").onclick = async () => {
    bg.remove();
    if (r.signed_out) { location.reload(); return; }
    state.myDivisions = await api("GET", "/api/my-divisions");
    if (r.active_division) state.activeDivision = r.active_division;
    state.view = { name: "settings" };
    renderApp();
  };
}
