// Run with: node --test internal/server/
import assert from "node:assert/strict";
import { test } from "node:test";
import { about, contrast, customTheme, group, reachableURL, search, span, startLine, step } from "./web/view.js";

const service = (over) => ({ port: 8000, name: "radar", autoName: "radar", live: true, remembered: true, kind: "project", lastSeen: "2026-01-01T00:00:00Z", ...over });

test("services are grouped by what a person cares about", () => {
  const spotify = service({ kind: "service", remembered: false });
  const scratch = service({ remembered: false });
  const old = service({ live: false });
  const recent = service({ live: false, lastSeen: "2026-02-01T00:00:00Z" });
  const groups = group([spotify, scratch, old, recent]);
  assert.deepEqual(groups, { running: [scratch], asleep: [recent, old], background: [spotify] });
});

test("search needs every word and puts the exact port first", () => {
  const a = service({ port: 3000, note: "talks to 8000" });
  const b = service({ port: 8000 });
  assert.deepEqual(search([a, b], ":8000"), [b, a]);
  assert.deepEqual(search([a, b], "radar talks"), [a]);
  assert.deepEqual(search([a, b], "nope"), []);
});

test("durations", () => {
  const minute = 60_000;
  assert.deepEqual([0, 5, 60, 47 * 60, 72 * 60].map((m) => span(0, m * minute)), ["", "5 min", "1 h", "47 h", "3 days"]);
});

test("start lines survive awkward folder names", () => {
  assert.equal(startLine({ dir: "~/dev/radar", command: "npm run dev" }), "cd ~/dev/radar && npm run dev");
  assert.equal(startLine({ dir: "~/my apps/ada's", command: "make" }), `cd ~/'my apps/ada'\\''s' && make`);
  assert.equal(startLine({ dir: "/", command: "x" }), "x");
});

test("links work from another device only when the service is exposed", () => {
  const url = "http://localhost:8000";
  assert.equal(reachableURL({ url }, "localhost"), url);
  assert.equal(reachableURL({ url }, "mac.tail.ts.net"), "");
  assert.equal(reachableURL({ url, exposed: true }, "mac.tail.ts.net"), "http://mac.tail.ts.net:8000/");
});

test("the title is not repeated under an identical name", () => {
  assert.equal(about({ name: "Radar", title: "radar" }), "");
  assert.equal(about({ name: "radar", title: "Paper Radar" }), "Paper Radar");
});

test("arrow keys stop at both ends of the list", () => {
  const ids = ["a", "b", "c"];
  assert.deepEqual([step(ids, "a", 1), step(ids, "c", 1), step(ids, "a", -1), step(ids, "", 1), step([], "a", 1)], ["b", "c", "a", "a", ""]);
});

test("custom themes are legible whatever the two colors", () => {
  const samples = ["#000000", "#ffffff", "#808080", "#ff0000", "#00ff00", "#0000ff", "#f5e050", "#102a43"];
  for (const back of samples) {
    for (const pick of samples) {
      const { colors } = customTheme(back, pick);
      for (const name of ["--text", "--soft", "--pick", "--port", "--spare", "--note"]) {
        assert.ok(contrast(colors[name], back) >= 4.5, `${name} ${colors[name]} on ${back}`);
      }
      assert.ok(contrast(colors["--on-pick"], colors["--pick"]) >= 4.5);
    }
  }
});
