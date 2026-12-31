"use strict";
const $ = (id) => document.getElementById(id);
const text = (id, value) => ($(id).textContent = value);
const date = (value) => new Date(value);
const clock = (value) =>
  date(value).toLocaleTimeString("fr-FR", {
    hour: "2-digit",
    minute: "2-digit",
  });
const stamp = (value) =>
  date(value).toLocaleDateString("fr-FR", {
    day: "2-digit",
    month: "2-digit",
  }) +
  " · " +
  clock(value);
const money = (value, digits = 2) =>
  (value / 1e6).toLocaleString("fr-FR", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }) + " €";
const duration = (ms) =>
  Math.floor(ms / 3600000) +
  " h " +
  String(Math.floor(ms / 60000) % 60).padStart(2, "0");
const esc = (value) =>
  String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll('"', "&quot;");
const states = {
  pending: "En attente",
  starting: "Démarrage",
  busy: "Occupé",
  idle: "Disponible",
  offline: "Hors ligne",
  draining: "En retrait",
  deleting: "Suppression",
  past: "Retiré",
};
const providers = { hetzner: "Hetzner", upcloud: "UpCloud" };
const providerName = (p) => providers[p] || p;
const kind = (type) =>
  type
    .toUpperCase()
    .replace(/-(\d+)XCPU-(\d+)GB$/, " $1 vCPU · $2 Go")
    .replace(/^STARTER /, "");
const hour = 3600000;
let state,
  filter = "all",
  limit = 12,
  action,
  name,
  revision,
  submitting = false,
  seq = 0;
function seconds(value) {
  const n = Math.round(value);
  if (n >= 3600) return duration(n * 1000);
  return n < 60 ? n + " s" : Math.floor(n / 60) + " min " + (n % 60) + " s";
}
function workload(s) {
  const q = s.Queue,
    a = q.Stats;
  const available = +date(s.QueueAt) > 0;
  const all = a || { Jobs: q.Count, OldestSeconds: q.OldestSeconds };
  const time = (value) => (value == null ? "—" : seconds(value));
  text("queued", available ? all.Jobs : "—");
  text("oldest", available && all.Jobs ? seconds(all.OldestSeconds) : "—");
  text("waited", a ? time(a.Last24Hours.WaitSeconds.Median) : "—");
  text(
    "queue",
    available
      ? (a
          ? "Linux : " +
            q.Count +
            " en attente" +
            (q.Count ? " depuis " + seconds(q.OldestSeconds) : "")
          : "Tous labels") +
          " · Seuil " +
          s.Window.Wait +
          " min · " +
          clock(s.QueueAt)
      : "File indisponible",
  );
  text("running", a ? a.Running : "—");
  text("median", a ? time(a.Last24Hours.RunSeconds.Median) : "—");
  text("p90", a ? time(a.Last24Hours.RunSeconds.P90) : "—");
  text(
    "sample",
    a
      ? a.Last24Hours.Completed + " jobs terminés en 24 h · Tous labels"
      : available
        ? "Statistiques non fournies par cette version de la forge"
        : "Statistiques indisponibles",
  );
  const groups = a ? a.ByLabels : [];
  $("labelDetails").hidden = !groups.length;
  text("labelSummary", "Détail par labels (" + groups.length + ")");
  $("labelList").replaceChildren(
    ...groups.map((g) => {
      const row = document.createElement("li");
      const title = document.createElement("strong");
      title.textContent = (g.Labels || []).join(", ") || "Sans label";
      const h = g.Last24Hours;
      row.append(
        title,
        [
          g.Jobs +
            " en attente" +
            (g.Jobs ? " depuis " + seconds(g.OldestSeconds) : ""),
          g.Running + " en cours",
          h.Completed + " terminés en 24 h",
          ...(h.Completed
            ? [
                "attente médiane " +
                  time(h.WaitSeconds.Median) +
                  ", max " +
                  time(h.WaitSeconds.Max),
                "durée médiane " +
                  time(h.RunSeconds.Median) +
                  ", P90 " +
                  time(h.RunSeconds.P90),
              ]
            : []),
        ].join(" · "),
      );
      return row;
    }),
  );
}
function render(s) {
  const first = !state;
  state = s;
  const w = s.Window,
    t = +date(s.Now),
    end = +date(w.End),
    start = +date(w.Start),
    open = end > t,
    active = s.Active || [];
  if (first && (!open || active.some((r) => r.Window !== w.ID)))
    $("scope").value = "day";
  $("scope").options[0].disabled = !w.ID;
  $("sync").className = "sync " + s.Mode;
  text(
    "sync",
    { observe: "Observation", demo: "Démonstration", live: "En direct" }[
      s.Mode
    ] +
      " · " +
      clock(t),
  );
  const warnings = [
    s.Warning,
    s.Decision,
    s.Requested && !open
      ? "La file attend votre accord. Ajoutez un runner ou ouvrez une fenêtre."
      : "",
  ].filter(Boolean);
  $("alerts").innerHTML = warnings
    .map((x) => '<p class="notice">' + esc(x) + "</p>")
    .join("");
  $("status").parentElement.classList.toggle("closed", !open);
  text("status", open ? "Fenêtre ouverte" : "Fenêtre fermée");
  text(
    "until",
    open ? "Jusqu’à " + clock(end).replace(":", " h ") : "En pause",
  );
  text(
    "remaining",
    open ? "Encore " + duration(end - t) : "Aucun ajout automatique",
  );
  $("progress").style.width =
    (open ? Math.max(0, (100 * (t - start)) / (end - start)) : 0) + "%";
  text("from", w.ID ? stamp(start) : "Pas de fenêtre");
  text("to", w.ID ? stamp(end) : "");
  text("capacity", active.length + " / " + w.Limit);
  text("budget", money(w.Budget));
  text("provider", "Machine · " + providerName(s.Provider));
  text("kind", kind(w.Type));
  text("edit", open ? "Modifier la fenêtre" : "Ouvrir une fenêtre");
  $("stop").hidden = !open && !active.length;
  document.querySelector("[data-action=add]").disabled =
    s.Mode === "observe" || !!s.Warning || !Object.keys(s.Prices || {}).length;
  workload(s);
  $("events").innerHTML =
    (s.Events || [])
      .map((e) => "<p><time>" + stamp(e.At) + "</time>" + esc(e.Text) + "</p>")
      .join("") || "Aucune activité.";
  ledger();
}
function ledger() {
  const t = +date(state.Now),
    scope = $("scope").value,
    w = state.Window,
    now = date(t);
  const rows = [
    ...(state.Active || []),
    ...(state.History || []).map((r) => ({ ...r, Phase: "past" })),
  ];
  const start =
    scope === "window"
      ? +date(w.Start)
      : scope === "day"
        ? t - 24 * hour
        : scope === "month"
          ? +new Date(now.getFullYear(), now.getMonth(), 1)
          : rows.reduce((v, r) => Math.min(v, +date(r.Created)), t - hour);
  const points = [];
  for (const r of rows) {
    const a = +date(r.Created),
      b = r.Ended ? +date(r.Ended) : t;
    const count = Math.max(1, Math.ceil((b - a) / hour));
    r.amount = 0;
    if (scope === "window" && r.Window !== w.ID) continue;
    for (let i = 0; i < count; i++) {
      const at = a + i * hour;
      if (at < start || at > t) continue;
      const price = r.Cost ? r.Cost / count : r.Rate;
      points.push([at, price]);
      r.amount += price;
    }
  }
  const total = points.reduce((n, p) => n + p[1], 0);
  text("total", money(total));
  text(
    "rate",
    money(
      (state.Active || []).reduce((n, r) => n + r.Rate, 0),
      4,
    ) + " / h en cours",
  );
  text(
    "chartnote",
    scope === "window"
      ? "Budget restant · " + money(w.Budget - total)
      : "Cumul des heures entamées",
  );
  chart(
    points.sort((a, b) => a[0] - b[0]),
    start,
    t,
    total,
  );
  text(
    "range",
    "Coûts · " + $("scope").selectedOptions[0].textContent.toLowerCase(),
  );
  const selected = rows
    .filter(
      (r) =>
        (scope === "window" ? r.Window === w.ID : r.amount || !r.Ended) &&
        (filter === "all" || (filter === "past") === !!r.Ended),
    )
    .sort(
      (a, b) =>
        Number(!!a.Ended) - Number(!!b.Ended) ||
        date(b.Created) - date(a.Created),
    );
  $("more").hidden = selected.length <= limit;
  $("list").innerHTML = selected.length
    ? '<table><thead><tr><th>Runner</th><th>État</th><th>Démarrage</th><th>Durée</th><th class="money">Coût estimé</th><th>Retrait</th></tr></thead><tbody>' +
      selected
        .slice(0, limit)
        .map(
          (r) =>
            "<tr><td>" +
            esc(r.Name) +
            '<span class="meta">' +
            esc(providerName(r.Provider)) +
            " · " +
            esc(kind(r.Type)) +
            (r.Window
              ? " · Fenêtre"
              : " · Manuel" +
                (r.Ended || ["draining", "deleting"].includes(r.Phase)
                  ? ""
                  : " · Retrait le " + stamp(r.Deadline))) +
            '</span></td><td><span class="state ' +
            r.Phase +
            '">' +
            states[r.Phase] +
            "</span></td><td>" +
            stamp(r.Created) +
            "</td><td>" +
            duration(
              Math.max(0, (r.Ended ? date(r.Ended) : t) - date(r.Created)),
            ) +
            '</td><td class="money">' +
            money(r.amount) +
            "</td><td>" +
            (r.Ended
              ? stamp(r.Ended)
              : ["deleting", "draining"].includes(r.Phase)
                ? "En cours"
                : '<button class="link" data-action="retire" data-name="' +
                  esc(r.Name) +
                  '">Retirer</button>') +
            "</td></tr>",
        )
        .join("") +
      "</tbody></table>"
    : '<p class="empty">Aucun runner pour cette sélection.</p>';
}
function chart(points, start, t, total) {
  const width = Math.max(230, $("chart").clientWidth),
    right = width - 5,
    left = 53,
    bottom = 130,
    ceiling = Math.ceil(Math.max(total, 100000) / 100000) * 100000;
  const x = (a) =>
    left + ((right - left) * (a - start)) / Math.max(1, t - start);
  const y = (v) => bottom - (115 * v) / ceiling;
  let line = "M" + left + " " + bottom,
    amount = 0,
    labels = "";
  for (const [a, v] of points) {
    amount += v;
    line += "H" + x(a) + "V" + y(amount);
  }
  line += "H" + right;
  for (let i = 0; i <= 4; i++) {
    const v = (ceiling * i) / 4;
    labels +=
      '<path d="M' +
      left +
      " " +
      y(v) +
      "H" +
      right +
      '" stroke="#dce4e0" stroke-dasharray="3 4"/><text y="' +
      (y(v) + 4) +
      '">' +
      money(v) +
      "</text>";
  }
  const n = width < 365 ? 2 : width < 490 ? 3 : 5;
  for (let i = 0; i <= n; i++) {
    const a = start + ((t - start) * i) / n;
    labels +=
      '<text x="' +
      x(a) +
      '" y="154" text-anchor="' +
      (i === 0 ? "start" : i === n ? "end" : "middle") +
      '">' +
      (i === n
        ? "Maintenant"
        : t - start > 24 * hour
          ? stamp(a).slice(0, 5)
          : clock(a)) +
      "</text>";
  }
  $("chart").innerHTML =
    '<svg role="img" aria-label="Coût cumulé depuis le ' +
    stamp(start) +
    " · " +
    money(total) +
    '" viewBox="0 0 ' +
    width +
    ' 162" fill="#546866" font-size="12"><defs><linearGradient id="wash" x2="0" y2="1"><stop stop-color="#b3e3d1" stop-opacity=".8"/><stop offset="1" stop-color="#d4f4e3" stop-opacity=".14"/></linearGradient></defs>' +
    labels +
    '<path d="' +
    line +
    'V130H53Z" fill="url(#wash)"/><path d="' +
    line +
    '" stroke="#08785b" stroke-width="2.5" stroke-linejoin="round" fill="none"/><circle cx="' +
    right +
    '" cy="' +
    y(total) +
    '" r="4" fill="#08785b"/></svg>';
}
function show(button) {
  action = button.dataset.action;
  name = button.dataset.name;
  revision = state.Revision;
  const w = state.Window,
    open = date(w.End) > date(state.Now);
  if (action === "settings" && open) action = "window";
  const add = action === "add",
    retire = action === "retire" || action === "stop";
  const titles = {
    add: "Ajouter un runner",
    stop: "Arrêter les runners",
    retire: "Retirer ce runner",
    window: open ? "Modifier la fenêtre" : "Ouvrir une fenêtre",
    settings: "Réglages",
  };
  text("title", titles[action]);
  text("error", "");
  text(
    "confirm",
    retire
      ? "Confirmer le retrait"
      : add
        ? "Créer maintenant"
        : open || action === "settings"
          ? "Enregistrer"
          : "Ouvrir la fenêtre",
  );
  $("confirm").classList.toggle("danger", retire);
  let end = date(w.End);
  if (!open) {
    end = new Date();
    end.setHours(8, 0, 0, 0);
    if (end <= new Date()) end.setDate(end.getDate() + 1);
  }
  const local = new Date(+end - end.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
  const field = (k, label, v, min, max, step = 1) =>
    "<label>" +
    label +
    '<input type="number" required name="' +
    k +
    '" min="' +
    min +
    '" max="' +
    max +
    '" step="' +
    step +
    '" value="' +
    v +
    '"></label>';
  const option = (value, label, selected) =>
    '<option value="' +
    esc(value) +
    '"' +
    (selected ? " selected" : "") +
    ">" +
    esc(label) +
    "</option>";
  const machines = (provider) =>
    Object.entries(state.Prices[provider] || {})
      .sort((a, b) => a[1] - b[1])
      .map(([k, v]) =>
        option(k, kind(k) + " · " + money(v, 4) + " / h", k === w.Type),
      )
      .join("");
  const machine =
    '<label class="wide">Machine' +
    (add ? "" : " · " + providerName(state.Provider)) +
    '<select name="Type" required>' +
    machines(state.Provider) +
    "</select></label>";
  const provider =
    '<label class="wide">Fournisseur<select name="Provider" required>' +
    Object.keys(state.Prices)
      .map((p) => option(p, providerName(p), p === state.Provider))
      .join("") +
    "</select></label>";
  $("fields").innerHTML = retire
    ? "<p>" +
      (name
        ? esc(name)
        : "La fenêtre sera fermée et tous les runners gérés seront retirés.") +
      " Les jobs en cours iront à leur terme.</p>"
    : add
      ? provider +
        machine +
        field("Minutes", "Durée", 2, 1, 24) +
        '<label>Unité<select id="unit"><option value="60">Heures</option><option value="1">Minutes</option></select></label>' +
        '<p id="quote" aria-live="polite"></p><p>Hors budget de la fenêtre. Chaque heure entamée est facturée, y compris pendant le retrait et la fin du job en cours.</p>'
      : (action === "window"
          ? '<label class="wide">Fin de la fenêtre · heure locale<input type="datetime-local" name="End" required value="' +
            local +
            '"></label>'
          : "") +
        machine +
        field("Budget", "Budget (€)", w.Budget / 1e6, 0.01, 1000, 0.01) +
        field("Limit", "Runners maximum", w.Limit, 1, 10) +
        field(
          "MaxRate",
          "Plafond (€/h par runner)",
          w.MaxRate / 1e6,
          0.001,
          10,
          0.000001,
        ) +
        field("Wait", "Attente (min)", w.Wait, 1, 120) +
        "<details><summary>Délais de création et de retrait</summary>" +
        field("Cooldown", "Entre deux ajouts (min)", w.Cooldown, 1, 120) +
        field("Idle", "Inactivité avant retrait (min)", w.Idle, 1, 180) +
        "</details><p>Le budget limite les créations. Un job en cours peut prolonger la facturation.</p>";
  if (add) {
    const fields = $("form").elements;
    const quote = () => {
      const unit = Number($("unit").value);
      fields.Minutes.max = 1440 / unit;
      const minutes = fields.Minutes.valueAsNumber * unit;
      const rate = state.Prices[fields.Provider.value][fields.Type.value];
      text(
        "quote",
        fields.Minutes.validity.valid
          ? "Retrait prévu le " +
              stamp(Date.now() + minutes * 60000) +
              " · " +
              money(rate * Math.ceil(minutes / 60), 4) +
              " pour la durée choisie."
          : "Choisissez une durée de 1 min à 24 h.",
      );
    };
    fields.Provider.onchange = () => {
      fields.Type.innerHTML = machines(fields.Provider.value);
      quote();
    };
    fields.Minutes.oninput = fields.Type.onchange = $("unit").onchange = quote;
    quote();
  }
  $("dialog").showModal();
}
async function request(command) {
  const n = ++seq;
  const res = await fetch(
    "/api",
    command
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(command),
        }
      : {},
  );
  if (!res.ok) throw Error(await res.text());
  const data = await res.json();
  if (n === seq) render(data);
}
function refresh() {
  if (!$("dialog").open && !submitting)
    request().catch(() => {
      text("sync", "Connexion interrompue");
      text(
        "alerts",
        "Données non actualisées. Nouvelle tentative automatique.",
      );
    });
}
$("form").onsubmit = async (ev) => {
  ev.preventDefault();
  if (submitting) return;
  const c = { Action: action, Name: name, Revision: revision };
  for (const [k, v] of new FormData(ev.target))
    c[k] =
      k === "End"
        ? date(v).toISOString()
        : ["Type", "Provider"].includes(k)
          ? v
          : ["Budget", "MaxRate"].includes(k)
            ? Math.round(v * 1e6)
            : Number(v);
  if (action === "add") {
    c.Quote = state.Prices[c.Provider][c.Type];
    c.Minutes *= Number($("unit").value);
  }
  submitting = true;
  $("confirm").disabled = true;
  text("error", "");
  try {
    if (action === "window")
      $("scope").value = (state.Active || []).some((r) => !r.Window)
        ? "day"
        : "window";
    if (action === "add" || action === "stop") {
      $("scope").value = "day";
      setFilter("all");
    }
    await request(c);
    $("dialog").close();
  } catch (err) {
    text("error", err.message);
  } finally {
    submitting = false;
    $("confirm").disabled = false;
  }
};
function setFilter(value) {
  filter = value;
  limit = 12;
  document
    .querySelectorAll("[data-filter]")
    .forEach((b) =>
      b.setAttribute("aria-pressed", String(b.dataset.filter === filter)),
    );
}
document.addEventListener("click", (ev) => {
  const b = ev.target.closest("button");
  if (!b) return;
  if (b.matches(".cancel,.close")) $("dialog").close();
  if (b.dataset.action && state) show(b);
  if (b.dataset.filter && state) {
    setFilter(b.dataset.filter);
    ledger();
  }
});
$("more").onclick = () => {
  limit += 20;
  ledger();
};
$("scope").onchange = () => {
  limit = 12;
  if (state) ledger();
};
window.onresize = () => {
  if (state) ledger();
};
refresh();
setInterval(refresh, 5000);
