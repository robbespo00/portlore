// Loaded before the page is drawn, so a saved theme does not flash.
// Built-in themes live in app.css, under [data-theme]. A custom one is saved
// as { colors: { "--back": "#...", ... }, light: false }.
const themes = {
  names: ["harbor", "forest", "brick", "daylight"],

  read(key) {
    try { return JSON.parse(localStorage.getItem(key)); } catch { return null; }
  },
  save(key, value) {
    try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* storage is off */ }
  },

  /** Shows a built-in theme, or "custom" with the given colors. */
  show(name, custom) {
    const root = document.documentElement;
    root.removeAttribute("style");
    root.dataset.theme = name;
    if (name !== "custom") return;
    for (const [property, color] of Object.entries(custom.colors)) root.style.setProperty(property, color);
    root.style.colorScheme = custom.light ? "light" : "dark";
  },
};

{
  const name = themes.read("theme");
  const custom = themes.read("custom-theme");
  if (themes.names.includes(name) || (name === "custom" && custom?.colors)) themes.show(name, custom);
}
