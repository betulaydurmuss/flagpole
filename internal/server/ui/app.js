/* flagpole panel: the board of switches, a flag's rules and rollouts,
   segments, the history and the SDK keys. */
(function () {
  "use strict";

  const $ = (s, r) => (r || document).querySelector(s);
  const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const pageEl = $("#page");

  const PAGES = {
    board: { render: boardPage },
    flag: { render: flagPage, nav: "board" },
    segments: { render: segmentsPage },
    history: { render: historyPage },
    sdk: { render: sdkPage },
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

  /* ---------- live updates ---------- */
  function listen() {
    const es = new EventSource("/api/stream" + (token ? "?token=" + encodeURIComponent(token) : ""));
    es.addEventListener("change", (e) => {
      const c = JSON.parse(e.data);
      const r = state.route;
      if (!r) return;
      if (r.page === "flag" && state.editing) {
        if (c.key === r.key) toast("This flag was just changed elsewhere; your edit will be refused until you reload.", true);
        return;
      }
      if (r.page === "board" || r.page === "history" || (r.page === "flag" && c.key === r.key) || (r.page === "segments" && c.kind === "segment")) render(true);
    });
  }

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

  /* ---------- one flag ---------- */
  async function flagPage(route) {
    const [envs, f] = await Promise.all([state.envs.length ? state.envs : api("/api/envs"), api("/api/flags/" + encodeURIComponent(route.key))]);
    state.envs = envs;
    const env = route.env && f.envs[route.env] ? route.env : (envs.find((e) => e.key === "prod") || envs[envs.length - 1]).key;
    const c = f.envs[env];
    const ro = readOnly() || f.archived;
    const two = f.variants.length === 2;
    const rolled = c.fallthrough.rollout && c.fallthrough.rollout.find((w) => w.variant === f.variants[1].name);
    const share = c.fallthrough.variant ? (c.fallthrough.variant === f.variants[1].name ? 100000 : 0) : rolled ? rolled.weight : 0;
    PAGES.flag.after = () => bindFlag(f, env);

    const rules = (c.rules || []).map((r) => `<li><div><div class="if">If ${r.conditions.map(condText).join(" and ")}</div>
        <div class="then">serve ${serveVisual(f, r.serve)}</div>${r.description ? `<div class="desc">${esc(r.description)}</div>` : ""}</div></li>`).join("");
    const hours = f.hours[env] || [];
    const peak = Math.max(1, ...hours.map((h) => h.total));
    const cols = hours.map((h) => `<div class="col" title="${esc(when(h.start))}: ${num(h.total)}">${f.variants.map((v) => (h.variants[v.name] ? `<i class="${kind(f, v.name)}" data-h="${h.variants[v.name] / peak}"></i>` : "")).join("")}</div>`).join("");
    const total = hours.reduce((a, h) => a + h.total, 0);
    const history = f.history.map((e) => `<li><time>${esc(when(e.time))}</time><span><b class="who">${esc(e.actor)}</b> ${esc(e.action)}</span><ul>${e.summary.map((s) => `<li>${esc(s)}</li>`).join("")}</ul></li>`).join("");
    const editable = { name: f.name, description: f.description, tags: f.tags || [], variants: f.variants, envs: f.envs };
    return `<p class="crumbs"><a href="#/">Flags</a> / ${esc(f.key)}</p>
      <div class="head"><div>
        <div class="title"><h1>${esc(f.name || f.key)}</h1><code>${esc(f.key)}</code><span class="chip">${esc(f.kind)}</span>${f.archived ? '<span class="chip on">archived</span>' : ""}<span class="sub">version ${f.version} · changed ${esc(ago(f.updated))}</span></div>
        ${f.description ? `<p class="sub">${esc(f.description)}</p>` : ""}
        ${f.tags && f.tags.length ? `<div class="tags">${f.tags.map((t) => `<span class="chip">${esc(t)}</span>`).join("")}</div>` : ""}
        <div class="variants">${f.variants.map((v) => `<span class="variant"><i class="sw ${kind(f, v.name)}"></i><b>${esc(v.name)}</b><code>${esc(JSON.stringify(v.value))}</code></span>`).join("")}</div>
      </div><div class="tools">${readOnly() ? "" : `<button type="button" class="btn" id="archive">${f.archived ? "Bring back" : "Archive"}</button>`}</div></div>
      <nav class="envtabs">${envs.map((e) => `<a href="#/flags/${esc(f.key)}?env=${esc(e.key)}" class="${e.key === env ? "on" : ""}"><i class="dot${f.envs[e.key] && f.envs[e.key].on ? " on" : ""}"></i>${esc(e.name)}</a>`).join("")}</nav>
      <div class="env">
        <div>
          <section class="panel">
            <div class="state"><button type="button" class="switch" id="onoff" role="switch" aria-checked="${c.on}" ${ro ? "disabled" : ""} aria-label="On in ${esc(env)}"></button>
              <span>${c.on ? `<b>On</b> in ${esc(env)}: the rules below decide.` : `<b>Off</b> in ${esc(env)}: everyone gets <b>${esc(c.off)}</b>.`}</span></div>
            <ol class="rules">${rules}<li class="fall"><div><div class="if">${rules ? "Everyone else" : "Everyone"}</div><div class="then">serve ${serveVisual(f, c.fallthrough)}</div></div></li></ol>
            ${two && !ro ? `<div class="slider"><span>Roll <b>${esc(f.variants[1].name)}</b> out to</span><input type="range" id="share" min="0" max="100" step="1" value="${Math.round(share / 1000)}"><output id="share-out">${Math.round(share / 1000)}%</output><button type="button" class="btn" id="share-save" disabled>Save</button></div>` : ""}
          </section>
          <section class="panel"><h2>Served in the last 24 hours</h2><p class="sub">${num(total)} evaluations in ${esc(env)}</p>
            <div class="usage">${cols}</div><div class="axis"><span>${hours.length ? esc(when(hours[0].start)) : ""}</span><span>now</span></div>
            <div class="legend">${f.variants.map((v) => `<span><i class="sw ${kind(f, v.name)}"></i>${esc(v.name)}</span>`).join("")}</div></section>
          <section class="panel json"><h2>Edit as JSON</h2><textarea id="json" spellcheck="false" ${ro ? "readonly" : ""} aria-label="The flag as JSON">${esc(JSON.stringify(editable, null, 2))}</textarea>
            ${ro ? "" : `<div class="acts"><button type="button" class="btn go" id="json-save">Save version ${f.version + 1}</button><span class="sub" id="json-msg">Rules, rollouts and variants for every environment.</span></div>`}</section>
        </div>
        <div>
          <section class="panel try"><h2>Try it</h2>
            <label for="try-key">User key</label><input id="try-key" value="u-1042">
            <label for="try-attrs">Attributes</label><textarea id="try-attrs" spellcheck="false">{"plan": "pro", "email": "someone@mail.example", "country": "TR", "app_version": "4.3.0"}</textarea>
            <button type="button" class="btn" id="try-go">Evaluate in ${esc(env)}</button><div class="out" id="try-out"></div></section>
          <section class="panel"><h2>History</h2><ul class="log narrow">${history || '<li class="empty">No changes.</li>'}</ul></section>
        </div>
      </div>`;
  }
  function bindFlag(f, env) {
    const save = async (edit, msg) => {
      const body = { version: f.version, flag: { name: f.name, description: f.description, tags: f.tags || [], variants: f.variants, envs: f.envs } };
      edit(body.flag);
      await api("/api/flags/" + encodeURIComponent(f.key), "PUT", body);
      toast(msg);
      state.editing = false;
      render(true);
    };
    const onoff = $("#onoff");
    if (onoff) onoff.addEventListener("click", async () => {
      try {
        await api(`/api/flags/${encodeURIComponent(f.key)}/toggle`, "POST", { env, on: !f.envs[env].on });
        toast(`turned ${f.envs[env].on ? "off" : "on"} in ${env}`);
        render(true);
      } catch (e) { toast(e.message, true); }
    });
    const range = $("#share");
    if (range) {
      range.addEventListener("input", () => { $("#share-out").textContent = range.value + "%"; $("#share-save").disabled = false; state.editing = true; });
      $("#share-save").addEventListener("click", () => {
        const w = Number(range.value) * 1000;
        const [a, b] = f.variants.map((v) => v.name);
        save((fl) => {
          fl.envs[env].fallthrough = w === 0 ? { variant: a } : w === 100000 ? { variant: b } : { rollout: [{ variant: b, weight: w }, { variant: a, weight: 100000 - w }], by: fl.envs[env].fallthrough.by };
        }, `${b} rolled out to ${range.value}% in ${env}`).catch((e) => toast(e.message, true));
      });
    }
    const json = $("#json");
    if (json) json.addEventListener("input", () => { state.editing = true; });
    const js = $("#json-save");
    if (js) js.addEventListener("click", () => {
      let edited;
      try { edited = JSON.parse(json.value); } catch (e) { $("#json-msg").textContent = "Not JSON: " + e.message; $("#json-msg").className = "err"; return; }
      save((fl) => Object.assign(fl, edited), "saved").catch((e) => { $("#json-msg").textContent = e.message; $("#json-msg").className = "err"; });
    });
    const arch = $("#archive");
    if (arch) arch.addEventListener("click", async () => {
      try {
        await api(`/api/flags/${encodeURIComponent(f.key)}/archive`, "POST", { archived: !f.archived });
        toast(f.archived ? "brought back" : "archived");
        render(true);
      } catch (e) { toast(e.message, true); }
    });
    $("#try-go").addEventListener("click", async () => {
      const out = $("#try-out");
      let attrs;
      try { attrs = JSON.parse($("#try-attrs").value || "{}"); } catch (e) { out.innerHTML = `<span class="err">Attributes are not JSON.</span>`; return; }
      try {
        const r = await api("/api/try", "POST", { env, flag: f.key, user: { key: $("#try-key").value, attrs } });
        const why = r.reason === "rule" ? `rule ${esc(r.rule)}` : esc(r.reason.replace("_", " "));
        out.innerHTML = `<span class="variant"><i class="sw ${kind(f, r.variant)}"></i><b>${esc(r.variant)}</b><code>${esc(JSON.stringify(r.value))}</code></span><p>because of ${why}${r.bucket >= 0 ? `, at ${pct(r.bucket)} of the rollout` : ""}.</p>`;
      } catch (e) { out.innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    });
  }

  /* ---------- segments ---------- */
  async function segmentsPage() {
    const segs = await api("/api/segments");
    const cards = segs.map((s) => `<section class="panel"><div class="title"><h1>${esc(s.name || s.key)}</h1><code>${esc(s.key)}</code></div>
        ${s.description ? `<p class="sub">${esc(s.description)}</p>` : ""}
        <h2>Always in</h2><p>${s.included && s.included.length ? s.included.map((k) => `<code>${esc(k)}</code>`).join(", ") : '<span class="sub">nobody listed</span>'}</p>
        ${s.excluded && s.excluded.length ? `<h2>Never in</h2><p>${s.excluded.map((k) => `<code>${esc(k)}</code>`).join(", ")}</p>` : ""}
        <h2>Also anyone whose</h2>${s.rules && s.rules.length ? `<ul class="rules">${s.rules.map((r) => `<li><div class="if">${r.map(condText).join(" and ")}</div></li>`).join("")}</ul>` : '<p class="sub">no rules</p>'}
        <p class="sub">version ${s.version} · changed ${esc(ago(s.updated))}</p></section>`).join("");
    return `<div class="head"><div><h1>Segments</h1><p class="sub">Groups of users that rules can name.</p></div></div><div class="cards">${cards || '<p class="empty">No segments yet.</p>'}</div>`;
  }

  /* ---------- history ---------- */
  async function historyPage() {
    const log = await api("/api/audit?n=300");
    const rows = log.map((e) => `<li><time>${esc(when(e.time))}</time><span><b class="who">${esc(e.actor)}</b>${esc(e.action)}</span>
      <div>${e.flag ? `<a class="subject" href="#/flags/${esc(e.flag)}">${esc(e.flag)}</a>` : `<span class="subject">segment ${esc(e.segment)}</span>`}<ul>${e.summary.map((s) => `<li>${esc(s)}</li>`).join("")}</ul></div></li>`).join("");
    return `<div class="head"><div><h1>History</h1><p class="sub">Every change, newest first.</p></div></div><section class="panel"><ul class="log">${rows || '<li class="empty">Nothing yet.</li>'}</ul></section>`;
  }

  /* ---------- sdk ---------- */
  async function sdkPage() {
    const envs = await api("/api/envs");
    const base = location.origin;
    const prod = envs.find((e) => e.key === "prod") || envs[0];
    return `<div class="head"><div><h1>SDK</h1><p class="sub">Each environment has its own key. It can read and evaluate flags, never change them.</p></div></div>
      <table class="keys"><thead><tr><th>Environment</th><th>SDK key</th></tr></thead><tbody>${envs.map((e) => `<tr><td>${esc(e.name)}</td><td><code>${esc(e.sdk_key)}</code></td></tr>`).join("")}</tbody></table>
      <h2>Go</h2><pre class="snip">c, err := client.New(ctx, "${esc(base)}", os.Getenv("FLAGPOLE_SDK_KEY"))
if err != nil {
	return err
}
defer c.Close()

user := client.User{Key: userID, Attrs: map[string]any{"plan": "pro"}}
if c.Bool("new-checkout", user, false) {
	// the new checkout
}</pre>
      <h2>Anything else</h2><pre class="snip">curl -s ${esc(base)}/sdk/v1/evaluate \\
  -H "Authorization: Bearer ${esc(prod ? prod.sdk_key : "")}" \\
  -d '{"user": {"key": "u-1042", "attrs": {"plan": "pro"}}}'</pre>`;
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
    listen();
    render();
  }
  start();
})();
