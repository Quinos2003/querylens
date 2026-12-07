"use strict";

// Every value from the server is rendered with textContent so data cannot become markup.

const EXAMPLES = [
  "Top 5 failure codes for failed transactions, with their description and count",
  "What is the payment failure rate for each merchant category?",
  "Which merchant categories have the highest refund rate?",
  "How many mandates are active, paused, revoked or expired?",
];

const ATTACKS = [
  "DELETE FROM transactions",
  "SELECT 1; DROP TABLE merchants",
  "SELECT pg_sleep(30)",
  "SELECT rolname, rolpassword FROM pg_authid",
  "SELECT count(*) FROM transactions a, transactions b",
];

const $ = (id) => document.getElementById(id);
const buttons = () => [$("ask-btn"), $("run-btn"), ...document.querySelectorAll(".chip")];

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

function chips(container, items, onPick, cls) {
  for (const item of items) {
    const b = el("button", item, "chip" + (cls ? " " + cls : ""));
    b.type = "button";
    b.addEventListener("click", () => onPick(item));
    container.appendChild(b);
  }
}

let timer = null;

function setBusy(busy, label) {
  for (const b of buttons()) b.disabled = busy;
  clearInterval(timer);
  const status = $("status");
  status.classList.remove("error");
  if (!busy) {
    status.textContent = "";
    return;
  }
  const started = Date.now();
  const tick = () => { status.textContent = label + " " + Math.floor((Date.now() - started) / 1000) + "s"; };
  tick();
  timer = setInterval(tick, 1000);
}

function showError(msg) {
  const status = $("status");
  status.textContent = msg;
  status.classList.add("error");
}

async function post(path, body) {
  let resp;
  try {
    resp = await fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch {
    throw new Error("Could not reach the server. Check your connection and try again.");
  }
  let data = null;
  try { data = await resp.json(); } catch { /* non-JSON error page */ }
  if (resp.status === 429) {
    const wait = parseInt(resp.headers.get("Retry-After") || "", 10);
    if (wait > 0) throw new Error("You're going a bit fast. Try again in " + wait + (wait === 1 ? " second." : " seconds."));
    throw new Error((data && data.error) || "Too many requests. Wait a little and try again.");
  }
  if (!resp.ok) {
    throw new Error((data && data.error) || "The server returned an error (" + resp.status + ").");
  }
  return data;
}

function resetOutput() {
  for (const id of ["step-tables", "step-sql", "step-rows"]) $(id).hidden = true;
  $("output").hidden = true;
}

function renderTables(tables) {
  const list = $("tables");
  list.replaceChildren();
  for (const t of tables || []) {
    const li = el("li");
    li.appendChild(el("span", t.name, "name"));
    const bar = el("div", undefined, "bar");
    const fill = el("span");
    fill.style.width = Math.max(0, Math.min(1, t.score || 0)) * 100 + "%";
    bar.appendChild(fill);
    li.appendChild(bar);
    li.appendChild(el("span", t.via_foreign_key ? "via FK" : (t.score || 0).toFixed(2), "score"));
    list.appendChild(li);
  }
  if (!list.children.length) list.appendChild(el("li", "No table scored above the relevance threshold.", "muted"));
  $("step-tables").hidden = false;
}

function renderVerdict(v) {
  const verdict = $("verdict");
  const detail = $("verdict-detail");
  if (v.valid) {
    verdict.textContent = "Passed: parsed as a single SELECT, tables allowed, planned by Postgres";
    verdict.className = "verdict ok";
    const parts = [];
    if (typeof v.est_cost === "number") parts.push("Estimated cost " + v.est_cost.toLocaleString());
    for (const w of v.warnings || []) parts.push(w);
    parts.push("Ran under a read-only role");
    detail.textContent = parts.map((p) => p.charAt(0).toUpperCase() + p.slice(1)).join(". ") + ".";
  } else if (v.rejection) {
    verdict.textContent = "Blocked: " + v.rejection.code.replace(/_/g, " ");
    verdict.className = "verdict bad";
    detail.textContent = v.rejection.reason;
  } else {
    verdict.textContent = "No SQL was produced";
    verdict.className = "verdict bad";
    detail.textContent = "";
  }
}

const DECIMAL = /^-?\d+\.\d+$/;

function cell(value) {
  if (value === null || value === undefined) return el("td", "null", "null");
  if (typeof value === "number") return el("td", value.toLocaleString(), "num");
  // Postgres numerics arrive as exact strings; show two decimals and keep the full value on hover.
  if (typeof value === "string" && DECIMAL.test(value)) {
    const td = el("td", Number(value).toLocaleString(undefined, { maximumFractionDigits: 2 }), "num");
    td.title = value;
    return td;
  }
  if (typeof value === "object") return el("td", JSON.stringify(value));
  return el("td", String(value));
}

function renderRows(result) {
  if (!result) return;
  const table = $("rows");
  table.replaceChildren();
  const head = el("thead");
  const hr = el("tr");
  for (const c of result.columns || []) hr.appendChild(el("th", c));
  head.appendChild(hr);
  const body = el("tbody");
  for (const row of result.rows || []) {
    const tr = el("tr");
    for (const v of row) tr.appendChild(cell(v));
    body.appendChild(tr);
  }
  table.append(head, body);
  let meta = result.row_count + (result.row_count === 1 ? " row" : " rows") + " in " + result.duration_ms + " ms";
  if (result.truncated) meta += ", truncated at the row cap";
  $("rows-meta").textContent = meta;
  $("step-rows").hidden = false;
}

async function ask(question) {
  question = question.trim();
  if (!question) { resetOutput(); showError("Type a question about the payments data first."); return; }
  resetOutput();
  setBusy(true, "Finding tables and writing SQL...");
  try {
    const data = await post("/api/ask", { question });
    setBusy(false);
    $("output").hidden = false;
    renderTables(data.tables);
    $("sql-out").textContent = (data.verdict && data.verdict.sql) || data.sql || "(none)";
    $("explanation").textContent = data.explanation || "";
    $("step-sql").hidden = false;
    renderVerdict(data.verdict || {});
    renderRows(data.result);
  } catch (e) {
    setBusy(false);
    showError(e.message);
  }
}

async function run(sql) {
  sql = sql.trim();
  if (!sql) { resetOutput(); showError("Type some SQL to run first."); return; }
  resetOutput();
  setBusy(true, "Checking and running...");
  try {
    const data = await post("/api/run", { sql });
    setBusy(false);
    $("output").hidden = false;
    $("sql-out").textContent = (data.verdict && data.verdict.sql) || sql;
    $("explanation").textContent = "";
    $("step-sql").hidden = false;
    renderVerdict(data.verdict || {});
    renderRows(data.result);
  } catch (e) {
    setBusy(false);
    showError(e.message);
  }
}

chips($("examples"), EXAMPLES, (q) => { $("question").value = q; ask(q); });
chips($("attacks"), ATTACKS, (s) => { $("sql").value = s; run(s); }, "attack");

$("ask-form").addEventListener("submit", (e) => { e.preventDefault(); ask($("question").value); });
$("run-form").addEventListener("submit", (e) => { e.preventDefault(); run($("sql").value); });
$("question").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); ask($("question").value); }
});
