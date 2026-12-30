// Pure functions behind the dashboard. No DOM here, so Node can test them.

/** Splits services into the three lists on the page. */
export function group(services) {
  const background = (s) => s.live && !s.remembered && s.kind !== "project";
  return {
    running: services.filter((s) => s.live && !background(s)),
    asleep: services.filter((s) => !s.live).sort((a, b) => b.lastSeen.localeCompare(a.lastSeen)),
    background: services.filter(background),
  };
}

/** Services matching every word of the query, exact ports first. */
export function search(services, query) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean).map((w) => w.replace(/^:/, ""));
  const text = (s) =>
    [s.port, ...(s.otherPorts ?? []), s.name, s.autoName, s.title, s.description, s.note, s.stack, s.dir]
      .join("\n").toLowerCase();
  const exact = (s) => words.includes(String(s.port));
  return services
    .filter((s) => words.every((w) => text(s).includes(w)))
    .sort((a, b) => exact(b) - exact(a));
}

/** "5 min", "3 h", "2 days", or nothing under a minute. */
export function span(from, to) {
  const minutes = Math.floor((to - from) / 60000);
  if (minutes < 1) return "";
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours} h`;
  return `${Math.floor(hours / 24)} days`;
}

/** The line to paste in a terminal to start a service again. */
export function startLine(service) {
  if (!service.command) return "";
  if (!service.dir || service.dir === "/") return service.command;
  return `cd ${quotePath(service.dir)} && ${service.command}`;
}

function quotePath(path) {
  if (/^[\w@%+=:,./~-]+$/.test(path)) return path;
  const quote = (s) => `'${s.replaceAll("'", `'\\''`)}'`;
  // The shell only expands ~ outside quotes.
  return path.startsWith("~/") ? "~/" + quote(path.slice(2)) : quote(path);
}

/**
 * The address of a service as seen from this browser. On another device,
 * "localhost" would be that device, and services bound to loopback cannot be
 * reached at all.
 */
export function reachableURL(service, pageHost) {
  if (!service.url) return "";
  if (["localhost", "127.0.0.1", "[::1]"].includes(pageHost)) return service.url;
  const url = new URL(service.url);
  if (url.hostname !== "localhost") return service.url;
  if (!service.exposed) return "";
  url.hostname = pageHost;
  return url.href;
}

/** What to say under the name: the page's own words, unless they repeat it. */
export function about(service) {
  if (service.description) return service.description;
  const same = (service.title ?? "").toLowerCase() === service.name.toLowerCase();
  return same ? "" : service.title ?? "";
}

/** The id delta places away from current in ids, stopping at both ends. */
export function step(ids, current, delta) {
  const at = ids.indexOf(current);
  if (at < 0) return ids[0] ?? "";
  return ids[Math.min(Math.max(at + delta, 0), ids.length - 1)];
}

const channels = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));

/** Blends two #rrggbb colors; amount 0 gives a, 1 gives b. */
function mix(a, b, amount) {
  const [x, y] = [channels(a), channels(b)];
  return "#" + x.map((c, i) => Math.round(c + (y[i] - c) * amount).toString(16).padStart(2, "0")).join("");
}

/** WCAG contrast ratio between two colors, from 1 to 21. */
export function contrast(a, b) {
  const luminance = (hex) => {
    const [r, g, blue] = channels(hex).map((c) => {
      const v = c / 255;
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * blue;
  };
  const [low, high] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

/** The first of two extremes that is easier to read on back. */
const inkOn = (back) => contrast("#ffffff", back) >= contrast("#000000", back) ? "#ffffff" : "#000000";

/** Moves color towards black or white until it is readable on back. */
function readable(color, back) {
  let result = color;
  for (let amount = 0.1; contrast(result, back) < 4.5 && amount <= 1; amount += 0.1) {
    result = mix(color, inkOn(back), amount);
  }
  return result;
}

/** A whole theme from a background and a highlight, legible for any pair. */
export function customTheme(back, pick) {
  const ink = inkOn(back);
  const light = ink === "#000000";
  const highlight = readable(pick, back);
  return {
    light,
    colors: {
      "--back": back,
      "--rule": mix(back, ink, 0.32),
      "--text": readable(mix(ink, back, 0.08), back),
      "--soft": readable(mix(ink, back, 0.35), back),
      "--pick": highlight,
      "--on-pick": inkOn(highlight),
      "--port": readable(mix(highlight, ink, 0.35), back),
      "--spare": readable(light ? "#1c7340" : "#b5e88f", back),
      "--note": readable(light ? "#7a4d00" : "#ffe08f", back),
    },
  };
}
