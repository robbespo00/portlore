import { about, customTheme, group, reachableURL, search, span, startLine, step } from "./view.js";

const POLL_MS = 3000;
const FAMILIES = [3000, 5173, 8000]; // where common dev servers start counting
const $ = (id) => document.getElementById(id);
const narrow = matchMedia("(max-width: 52rem)");

const state = {
  services: null,
  selected: "", // id of the service in the details pane
  checked: null, // what the server said about a typed port nobody owns
  backgroundOpen: false,
  editing: null,
  drawn: {}, // what each part of the page currently shows
};

// ---- Server ----------------------------------------------------------------

async function api(path, options) {
  const response = await fetch(path, options);
  if (response.status === 204) return null;
  const body = await response.json();
  if (!response.ok) throw new Error(body.error);
  return body;
}

async function refresh() {
  try {
    state.services = (await api("/api/snapshot")).services;
    problem("");
  } catch (error) {
    problem(error instanceof TypeError
      ? "portlore has stopped, so this list may be out of date. Start it again with: portlore serve"
      : `Could not read the ports: ${error.message}`);
  }
  render();
}

async function refreshFree() {
  const families = await Promise.all(FAMILIES.map(async (from) => {
    const found = await api(`/api/free?from=${from}&count=4`).catch(() => ({ ports: [] }));
    return [from, found.ports];
  }));
  if (!changed("free", families)) return;
  keepFocus(() => $("free-ports").replaceChildren(...families.flatMap(([from, ports]) => [
    h("span", {}, `from ${from}`),
    h("div", {}, ...ports.map((port) => spare(port))),
  ])));
}

function spare(port) {
  const button = h("button", { type: "button", className: "spare", ariaLabel: `Copy ${port}`, data: { key: `free${port}` } }, String(port));
  button.addEventListener("click", () => copy(String(port)));
  return button;
}

// A typed port that nobody owns still deserves an answer.
let checking = 0;
async function checkPort() {
  const port = Number($("search").value.trim().replace(/^:/, ""));
  const ticket = ++checking;
  state.checked = null;
  if (Number.isInteger(port) && port >= 1 && port <= 65535) {
    const status = await api(`/api/ports/${port}`).catch(() => null);
    if (ticket !== checking) return;
    state.checked = status;
  }
  render();
}

// ---- Page ------------------------------------------------------------------

/** Creates an element. Text always goes through textContent, never HTML. */
function h(tag, props = {}, ...children) {
  const { data, ...rest } = props;
  const element = Object.assign(document.createElement(tag), rest);
  Object.assign(element.dataset, data);
  element.append(...children.filter((c) => c !== "" && c != null));
  return element;
}

/** Rebuilding a part drops hover and selection, so skip it if nothing moved. */
function changed(part, value) {
  const now = JSON.stringify(value);
  if (state.drawn[part] === now) return false;
  state.drawn[part] = now;
  return true;
}

function keepFocus(draw) {
  const key = document.activeElement?.dataset?.key;
  draw();
  if (key) document.querySelector(`[data-key="${CSS.escape(key)}"]`)?.focus({ preventScroll: true });
}

/** The services on screen. Times are to the minute, so they rarely change. */
function visible() {
  const query = $("search").value.trim();
  const now = Date.now();
  const services = (query ? search(state.services, query) : state.services).map((s) => ({
    ...s,
    lastSeen: s.live ? "" : s.lastSeen,
    age: s.live ? (s.startedAt ? span(Date.parse(s.startedAt), now) || "just now" : "") : span(Date.parse(s.lastSeen), now),
  }));
  return { query, services, ...group(services) };
}

function render() {
  if (!state.services) return;
  const view = visible();
  const { query, services, running, asleep, background } = view;
  if (!services.some((s) => s.id === state.selected)) {
    // On a phone, details open under a row, so wait for a tap.
    state.selected = narrow.matches ? "" : (running[0] ?? asleep[0] ?? (query && background[0]) ?? {}).id ?? "";
  }

  if (changed("lists", [query, services, state.backgroundOpen, narrow.matches])) {
    const panes = [];
    if (running.length || !query) panes.push(pane(`Running (${running.length})`, running, "Nothing yet. Start a dev server and it appears here."));
    if (asleep.length) panes.push(pane(`Asleep (${asleep.length})`, asleep));
    if (background.length) panes.push(backgroundPane(background, query));
    if (query && !services.length) panes.unshift(pane("Results", [], `Nothing here matches “${query}”.`));
    keepFocus(() => {
      $("aside").prepend($("details")); // rescue it from the list being replaced
      $("lists").replaceChildren(...panes);
    });
  }
  renderDetails(services);
}

function pane(title, services, empty = "") {
  return h("section", { className: "pane" }, h("h2", {}, title),
    services.length ? h("ul", {}, ...services.map(row)) : h("p", { className: "row hint" }, h("span", { style: "grid-column: 1 / -1; white-space: normal" }, empty)));
}

function backgroundPane(services, query) {
  const details = h("details", { className: "pane", open: state.backgroundOpen || query !== "" },
    h("summary", {}, `Apps and system (${services.length})`), h("ul", {}, ...services.map(row)));
  details.addEventListener("toggle", () => { if (!$("search").value) state.backgroundOpen = details.open; });
  return details;
}

function urlOf(s) {
  return s.live ? reachableURL(s, location.hostname) : "";
}

function row(s) {
  const url = urlOf(s);
  const props = { className: "name", data: { key: `row${s.id}`, id: s.id } };
  const name = url
    ? h("a", { ...props, href: url, target: "_blank", rel: "noopener" }, s.name)
    : h("button", { ...props, type: "button" }, s.name);
  const hint = s.live ? [s.stack, s.age].filter(Boolean).join(", ") : s.age ? `${s.age} ago` : "just stopped";
  const line = h("div", { className: `row ${s.live ? "live" : "asleep"}`, data: { row: s.id } },
    h("span", { className: "port" }, String(s.port)), name, h("span", { className: "hint", title: hint }, hint));
  name.addEventListener("focus", () => select(s.id));
  line.addEventListener("click", () => select(s.id));
  return h("li", {}, line);
}

function select(id) {
  state.selected = id;
  if (state.services) renderDetails(visible().services);
}

function renderDetails(services) {
  const s = services.find((x) => x.id === state.selected);
  for (const line of document.querySelectorAll("[data-row]")) line.classList.toggle("selected", line.dataset.row === s?.id);

  const box = $("details");
  const home = narrow.matches && s ? document.querySelector(`[data-row="${s.id}"]`)?.parentElement : null;
  if (home ? box.parentElement !== home : box.parentElement !== $("aside")) {
    if (home) home.append(box); else $("aside").prepend(box);
  }
  box.hidden = !s && !state.checked;
  if (!changed("details", [s, s ? null : state.checked])) return;
  keepFocus(() => box.replaceChildren(...(s ? describe(s) : state.checked ? answer(state.checked) : [])));
}

function describe(s) {
  const url = urlOf(s);
  const address = `localhost:${s.port}`;
  const icon = s.icon ? h("img", { src: `/api/services/${s.id}/icon`, alt: "" }) : null;
  icon?.addEventListener("error", () => icon.remove());

  const facts = [
    ["project", s.name === s.autoName ? "" : s.autoName],
    ["folder", s.dir === "/" ? "" : s.dir],
    ["runs on", s.stack],
    ["started", s.command],
    ["up for", s.live ? s.age : ""],
    ["last seen", s.live ? "" : s.age ? `${s.age} ago` : "just now"],
    ["also on", s.otherPorts?.join(", ")],
    ["network", !s.live ? "" : s.exposed ? "visible to other devices" : "this computer only"],
  ].filter(([, value]) => value);

  const buttons = [];
  if (url) buttons.push(h("a", { className: "primary", href: url, target: "_blank", rel: "noopener", data: { key: "open" } }, "Open"));
  if (s.command) buttons.push(button("Copy start command", "copy", () => copy(startLine(s))));
  buttons.push(button("Edit", "edit", () => openEditor(s)));

  const summary = about(s);
  return [
    h("h2", {}, s.name),
    h("p", { className: "address" }, icon, url ? h("a", { href: url, target: "_blank", rel: "noopener", tabIndex: -1 }, address) : address),
    summary && h("p", {}, summary),
    s.takenBy && h("p", { className: "warn" }, `Its port is now used by ${s.takenBy}`),
    h("dl", {}, ...facts.flatMap(([term, value]) => [h("dt", {}, term), h("dd", {}, value)])),
    s.note && h("p", { className: "note" }, s.note),
    h("div", { className: "buttons" }, ...buttons),
  ].filter(Boolean);
}

/** What to say about a port that belongs to no service in the list. */
function answer({ port, status }) {
  const [headline, text] = {
    portlore: ["is this page", ""],
    busy: ["is taken", "But by a process portlore cannot see. It probably belongs to another user."],
  }[status] ?? ["is free", "No project you have run here uses it."];
  const parts = [h("h2", {}, `Port ${port}`), h("p", { className: "address" }, `${port} ${headline}`)];
  if (text) parts.push(h("p", {}, text));
  if (status === "free") {
    const copyIt = button(`Copy ${port}`, "copy-checked", () => copy(String(port)));
    copyIt.style.marginTop = "1rem";
    parts.push(h("div", { className: "buttons" }, copyIt));
  }
  return parts;
}

function button(label, key, action) {
  const element = h("button", { type: "button", data: { key } }, label);
  element.addEventListener("click", action);
  return element;
}

function problem(text) {
  $("problem").textContent = text;
  $("problem").hidden = !text;
}

let toastTimer;
function toast(text) {
  $("toast").textContent = text;
  $("toast").classList.add("shown");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $("toast").classList.remove("shown"), 2500);
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast(`Copied: ${text}`);
  } catch { // the clipboard needs HTTPS or localhost
    toast(`Copying is blocked here: ${text}`);
  }
}

// ---- Editor ----------------------------------------------------------------

function openEditor(s) {
  state.editing = s;
  $("editor-title").textContent = `${s.autoName} on ${s.port}`;
  $("editor-name").value = s.name === s.autoName ? "" : s.name;
  $("editor-name").placeholder = s.autoName;
  $("editor-note").value = s.note ?? "";
  $("editor-problem").hidden = true;
  $("editor-forget").hidden = s.live; // a running service would come straight back
  $("editor").showModal();
}

async function change(options, message) {
  try {
    await api(`/api/services/${state.editing.id}`, options);
  } catch (error) {
    $("editor-problem").textContent = `Not saved: ${error.message}`;
    $("editor-problem").hidden = false;
    return;
  }
  $("editor").close();
  toast(message);
  await refresh();
}

$("editor-form").addEventListener("submit", (event) => {
  event.preventDefault();
  const body = JSON.stringify({ name: $("editor-name").value, note: $("editor-note").value });
  change({ method: "PATCH", headers: { "Content-Type": "application/json" }, body }, "Saved");
});
$("editor-cancel").addEventListener("click", () => $("editor").close());
$("editor-forget").addEventListener("click", () => change({ method: "DELETE" }, `Forgot ${state.editing.name}`));

// ---- Colors ----------------------------------------------------------------

function openColors() {
  const css = getComputedStyle(document.documentElement);
  $("custom-back").value = css.getPropertyValue("--back").trim();
  $("custom-pick").value = css.getPropertyValue("--pick").trim();
  paintThemes();
  $("colors").showModal();
}

function paintThemes() {
  const current = document.documentElement.dataset.theme;
  const names = themes.read("custom-theme")?.colors ? [...themes.names, "custom"] : themes.names;
  keepFocus(() => $("themes").replaceChildren(...names.map((name) => {
    const swatches = ["--pick", "--port", "--spare"].map((color) => h("i", { style: `background: var(${color})` }));
    const choice = h("button", { type: "button", className: "theme", ariaPressed: String(name === current), data: { theme: name, key: `theme-${name}` } },
      h("span", {}, name === "custom" ? "your own" : name), ...swatches);
    if (name === "custom") {
      for (const [property, color] of Object.entries(themes.read("custom-theme").colors)) choice.style.setProperty(property, color);
    }
    choice.addEventListener("click", () => useTheme(name));
    return choice;
  })));
}

function useTheme(name) {
  themes.show(name, themes.read("custom-theme"));
  themes.save("theme", name);
  paintThemes();
}

for (const input of [$("custom-back"), $("custom-pick")]) {
  input.addEventListener("input", () => {
    themes.save("custom-theme", customTheme($("custom-back").value, $("custom-pick").value));
    useTheme("custom");
  });
}

// ---- Controls --------------------------------------------------------------

function selected() {
  return state.services?.find((s) => s.id === state.selected);
}

function moveBy(delta) {
  const names = [...document.querySelectorAll("#lists .name")].filter((n) => n.checkVisibility());
  const inList = document.activeElement?.classList.contains("name");
  const next = step(names.map((n) => n.dataset.id), inList || !$("search").matches(":focus") ? state.selected : "", delta);
  names.find((n) => n.dataset.id === next)?.focus();
}

const keys = {
  "ArrowDown": () => moveBy(1),
  "j": () => moveBy(1),
  "ArrowUp": () => moveBy(-1),
  "k": () => moveBy(-1),
  "/": () => $("search").focus(),
  "n": () => { const s = selected(); if (s) openEditor(s); },
  "c": () => {
    const s = selected();
    if (s?.command) copy(startLine(s)); else if (s) toast(`portlore does not know how ${s.name} was started`);
  },
  "f": () => document.querySelector(".spare")?.focus(),
  "t": openColors,
  "Enter": () => {
    const s = selected();
    const url = s && urlOf(s);
    if (url) window.open(url, "_blank", "noopener"); else if (s) toast(`${s.name} has no page to open`);
  },
};

document.addEventListener("keydown", (event) => {
  if (event.metaKey || event.ctrlKey || event.altKey || document.querySelector("dialog[open]")) return;
  const typing = event.target === $("search");
  if (typing && event.key === "Escape") {
    $("search").value = "";
    $("search").blur();
    state.checked = null;
    render();
    return;
  }
  if (typing && !["ArrowDown", "Enter"].includes(event.key)) return;
  // Enter already works on whatever link or button has the focus.
  if (event.key === "Enter" && event.target.closest("a, button, summary")) return;
  const action = Object.hasOwn(keys, event.key) && keys[event.key];
  if (!action) return;
  event.preventDefault();
  action();
});
for (const hint of document.querySelectorAll("[data-press]")) {
  hint.addEventListener("click", () => keys[hint.dataset.press]());
}

$("search").addEventListener("input", () => {
  state.selected = ""; // follow the best match while typing
  render();
  checkPort();
});
narrow.addEventListener("change", render);

async function tick() {
  if (document.hidden) return;
  await refresh();
  await refreshFree();
}
document.addEventListener("visibilitychange", tick);
await tick();
setInterval(tick, POLL_MS);
