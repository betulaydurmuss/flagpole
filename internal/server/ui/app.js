/* flagpole panel: the board of switches, a flag's rules and rollouts,
   segments, the history and the SDK keys. */
(function () {
  "use strict";

  const $ = (s, r) => (r || document).querySelector(s);
  const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const pageEl = $("#page");

  const PAGES = {
    board: { render: boardPage },
  };

  const state = { meta: null, envs: [], route: null, seq: 0, filter: "", tag: "", editing: false };

  /* ---------- token and API ---------- */
  const params = new URLSearchParams(location.search);
  let token = "";
  try {
    if (params.get("token")) sessionStorage.setItem("flagpole-token", params.get("token"));
    token = sessionStorage.getItem("flagpole-token") || "";
  } catch (e) {
    token = params.get("token") || "";
  }
  const actorEl = $("#actor");
  try { actorEl.value = localStorage.getItem("flagpole-actor") || ""; } catch (e) { /* private mode */ }
  actorEl.addEventListener("change", () => { try { localStorage.setItem("flagpole-actor", actorEl.value.trim()); } catch (e) { /* private mode */ } });

  async function api(path, method, body) {
    const headers = {};
    if (token) headers.Authorization = "Bearer " + token;
    if (method && method !== "GET") {
      headers["X-Flagpole-Action"] = "1";
      headers["X-Flagpole-Actor"] = actorEl.value.trim() || "panel";
    }
    if (body) headers["Content-Type"] = "application/json";
    const res = await fetch(path, { method: method || "GET", headers, body: body ? JSON.stringify(body) : undefined });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || res.status + " " + res.statusText);
    return data;
  }

  /* ---------- helpers ---------- */
  let toastTimer = null;
  function toast(msg, bad) {
    const t = $("#toast");
    t.textContent = msg;
    t.className = "toast" + (bad ? " bad" : "");
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, 3500);
  }
  const pct = (w) => String(Math.round(w / 10) / 100).replace(/\.0+$/, "") + "%";
  const num = (n) => Number(n || 0).toLocaleString("en-GB");
  function ago(iso) {
    const s = (Date.now() - Date.parse(iso)) / 1000;
    if (s < 90) return "just now";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    const d = Math.round(s / 86400);
    return d === 1 ? "yesterday" : d + " days ago";
  }
  function when(iso) {
    return new Date(iso).toLocaleString("en-GB", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
  }
  // A variant's colour class follows its place in the flag.
  const kind = (f, name) => "k" + Math.max(0, f.variants.findIndex((v) => v.name === name)) % 6;
  const OPS = { is: "is", in: "is one of", contains: "contains", starts_with: "starts with", ends_with: "ends with", matches: "matches", lt: "is below", lte: "is at most", gt: "is above", gte: "is at least", version_lt: "is a version before", version_gte: "is version", exists: "is set" };
  function condText(c) {
    const not = c.negate ? " not" : "";
    if (c.op === "in_segment") return `user is${not} in <b>${c.values.map(esc).join("</b> or <b>")}</b>`;
    if (c.op === "exists") return `<b>${esc(c.attr)}</b> is${not} set`;
    const op = OPS[c.op] || c.op;
    const tail = c.op === "version_gte" ? " or later" : "";
    return `<b>${esc(c.attr)}</b>${c.negate ? " does not satisfy" : ""} ${esc(op)} <b>${c.values.map(esc).join("</b>, <b>")}</b>${tail}`;
  }
  function serveText(f, s) {
    if (s.variant) return esc(s.variant);
    return s.rollout.map((w) => `${esc(w.variant)} ${pct(w.weight)}`).join(" / ") + (s.by ? ` by ${esc(s.by)}` : "");
  }
  function serveVisual(f, s) {
    if (s.variant) return `<span class="variant"><i class="sw ${kind(f, s.variant)}"></i>${esc(s.variant)}</span>`;
    return `<div class="rollbar">${s.rollout.map((w) => `<i class="${kind(f, w.variant)}" data-w="${w.weight / 100000}" title="${esc(w.variant)} ${pct(w.weight)}"></i>`).join("")}</div>
      <div class="legend">${s.rollout.map((w) => `<span><i class="sw ${kind(f, w.variant)}"></i>${esc(w.variant)} ${pct(w.weight)}</span>`).join("")}${s.by ? `<span>bucketed by ${esc(s.by)}</span>` : ""}</div>`;
  }
  function sizeAll() {
    document.querySelectorAll("[data-w]").forEach((el) => { el.style.width = (parseFloat(el.dataset.w) * 100).toFixed(2) + "%"; });
    document.querySelectorAll("[data-h]").forEach((el) => { el.style.height = (parseFloat(el.dataset.h) * 100).toFixed(2) + "%"; });
  }
  const readOnly = () => state.meta && state.meta.read_only;

  /* ---------- router ---------- */
  function parse() {
    const h = location.hash.replace(/^#\/?/, "");
    const [path, query] = h.split("?");
    const parts = path.split("/").filter(Boolean).map(decodeURIComponent);
    const q = new URLSearchParams(query || "");
    if (parts[0] === "flags" && parts[1]) return { page: "flag", key: parts[1], env: q.get("env"), q };
    return { page: PAGES[parts[0]] ? parts[0] : "board", q };
  }
  async function render(quiet) {
    const route = parse();
    state.route = route;
    const seq = ++state.seq;
    const nav = PAGES[route.page].nav || route.page;
    document.querySelectorAll(".nav a").forEach((a) => a.classList.toggle("on", a.dataset.page === nav));
    try {
      const html = await PAGES[route.page].render(route);
      if (seq !== state.seq) return;
      const y = window.scrollY;
      pageEl.innerHTML = html;
      sizeAll();
      if (PAGES[route.page].after) PAGES[route.page].after(route);
      if (quiet) window.scrollTo(0, y);
    } catch (e) {
      if (seq !== state.seq) return;
      pageEl.innerHTML = `<p class="err">${esc(e.message)}</p>`;
    }
  }
  window.addEventListener("hashchange", () => { state.editing = false; render(); });

  /* ---------- board ---------- */
  function cellText(f, c) {
    if (!c) return `<span class="what">-</span>`;
    if (!c.on) return `<span class="what">off<small>serves ${esc(c.off)}</small></span>`;
    const rules = c.rules && c.rules.length ? `${c.rules.length} rule${c.rules.length > 1 ? "s" : ""}, then ` : "";
    const fall = c.fallthrough;
    if (fall.variant) return `<span class="what">${rules}${esc(fall.variant)}<small>${rules ? "everyone else" : "everyone"}</small></span>`;
    const bar = `<span class="mini">${fall.rollout.map((w) => `<i class="${kind(f, w.variant)}" data-w="${w.weight / 100000}"></i>`).join("")}</span>`;
    return `<span class="what">${rules}${serveText(f, fall)}${bar}</span>`;
  }
  async function boardPage(route) {
    const archived = route.q.get("archived") === "1";
    const [envs, rows] = await Promise.all([api("/api/envs"), api("/api/flags" + (archived ? "?archived=1" : ""))]);
    state.envs = envs;
    const tags = [...new Set(rows.flatMap((r) => r.tags || []))].sort();
    const shown = rows.filter((r) => (!state.tag || (r.tags || []).includes(state.tag)) &&
      (!state.filter || (r.key + " " + (r.name || "") + " " + (r.description || "")).toLowerCase().includes(state.filter.toLowerCase())));
    PAGES.board.after = () => {
      const q = $("#filter");
      q.value = state.filter;
      q.addEventListener("input", () => { state.filter = q.value; render(true).then(() => { const f = $("#filter"); f.focus(); f.setSelectionRange(f.value.length, f.value.length); }); });
      document.querySelectorAll("[data-tag]").forEach((c) => c.addEventListener("click", () => { state.tag = state.tag === c.dataset.tag ? "" : c.dataset.tag; render(true); }));
      document.querySelectorAll(".switch[data-key]").forEach((sw) => sw.addEventListener("click", () => toggle(sw)));
    };
    const head = envs.map((e) => `<th>${esc(e.name)}</th>`).join("");
    const body = shown.map((r) => `<tr>
        <td class="name"><a href="#/flags/${esc(r.key)}">${esc(r.name || r.key)}</a><span class="key">${esc(r.key)}</span>${r.description ? `<p>${esc(r.description)}</p>` : ""}</td>
        ${envs.map((e) => {
          const c = r.envs[e.key];
          return `<td><div class="cell"><button type="button" class="switch" role="switch" aria-checked="${c && c.on ? "true" : "false"}" aria-label="${esc(r.key)} in ${esc(e.name)}" data-key="${esc(r.key)}" data-env="${esc(e.key)}" ${readOnly() || archived ? "disabled" : ""}></button>${cellText(r, c)}</div></td>`;
        }).join("")}
        <td class="hide-sm mono">${num(r.usage.prod || Object.values(r.usage).reduce((a, b) => a + b, 0))}</td>
      </tr>`).join("");
    return `<div class="head"><div><h1>${archived ? "Archived flags" : "Flags"}</h1><p class="sub">${shown.length} of ${rows.length} · <a href="#/${archived ? "" : "?archived=1"}">${archived ? "back to the live ones" : "archived ones"}</a></p></div>
        <div class="tools"><input type="search" id="filter" placeholder="Filter" aria-label="Filter flags">${tags.map((t) => `<span class="chip${t === state.tag ? " on" : ""}" data-tag="${esc(t)}">${esc(t)}</span>`).join("")}</div></div>
      ${shown.length ? `<table class="board"><thead><tr><th>Flag</th>${head}<th class="hide-sm">Served, 24 h</th></tr></thead><tbody>${body}</tbody></table>` : `<p class="empty">No flags${state.filter || state.tag ? " match" : " yet"}.</p>`}`;
  }
  async function toggle(sw) {
    const on = sw.getAttribute("aria-checked") !== "true";
    sw.disabled = true;
    try {
      await api(`/api/flags/${encodeURIComponent(sw.dataset.key)}/toggle`, "POST", { env: sw.dataset.env, on });
      toast(`${sw.dataset.key} turned ${on ? "on" : "off"} in ${sw.dataset.env}`);
      render(true);
    } catch (e) {
      toast(e.message, true);
      sw.disabled = false;
    }
  }

  /* ---------- start ---------- */
  async function start() {
    try {
      state.meta = await api("/api/meta");
      $("#foot").innerHTML = `<span>${state.meta.mode === "demo" ? "demo: an invented shop's flags, kept in memory" : "flags saved in the data directory"}</span>${state.meta.read_only ? "<span>read-only</span>" : ""}<span>flagpole ${esc(state.meta.version)}</span>`;
    } catch (e) {
      pageEl.innerHTML = `<p class="err">${esc(e.message)}</p>`;
      return;
    }
    render();
  }
  start();
})();
