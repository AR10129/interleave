"use strict";

const $ = (id) => document.getElementById(id);
const worker = new Worker("worker.js");

let programs = [];
let program, fixed = false;
let result = null;
let step = 0;
let timer = 0;
let at = (i) => 0; // where a step sits on the track

const COLORS = ["#4d5c68", "#007d9c", "#b14a00", "#6b3fa0"];
const FURS = ["#cfdbe3", "#6ad7e5", "#ffc46b", "#cdb4f0"];
const color = (g) => COLORS[g % 4];
const icon = (name) => `#i-${name}`;

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  const { style, ...rest } = props;
  Object.assign(node, rest);
  for (const [k, v] of Object.entries(style || {})) node.style.setProperty(k, v);
  node.append(...children);
  return node;
}

function svg(tag, attrs, text) {
  const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  if (text) node.textContent = text;
  return node;
}

// A goroutine's gopher: asleep while blocked, crossed eyes once it has failed.
function gopher(g, status) {
  const root = svg("svg", { class: "gopher", viewBox: "0 0 64 74", "aria-hidden": "true", style: `--fur:${FURS[g % 4]}` });
  const eyes = { blocked: "eyes-shut", failed: "eyes-cross" }[status] || "eyes-open";
  for (const part of ["gopher", eyes, "snout"]) root.append(svg("use", { href: `#${part}` }));
  return root;
}

const calm = matchMedia("(prefers-reduced-motion: reduce)");
let watching = false; // play as soon as the result arrives

worker.onerror = () => fail("The engine could not start.");
worker.onmessage = ({ data }) => {
  if (data.error) return fail(data.error);
  if (data.programs) {
    programs = data.programs;
    for (const p of programs) {
      $("programs").append(el("li", {},
        el("button", { type: "button", onclick: () => watch(p.ID), onmouseenter: () => preview(p.ID), onfocus: () => preview(p.ID) },
          el("strong", { textContent: p.Title }),
          el("span", { className: "pill", textContent: "Watch" }))));
    }
    const [id, version] = location.hash.slice(1).split("/");
    open(programs.some((p) => p.ID === id) ? id : programs[0].ID, version === "fixed");
    if (!calm.matches) startTour();
    return;
  }
  if (data.id !== program.ID || data.fixed !== fixed) return; // a newer choice was made
  result = data.result;
  showResult();
};

function fail(message) {
  $("main").hidden = true;
  $("loading").hidden = false;
  $("loading").textContent = `The demo stopped: ${message} Reload the page to try again.`;
}

function open(id, useFixed) {
  pause();
  program = programs.find((p) => p.ID === id);
  fixed = useFixed;
  history.replaceState(null, "", `#${id}${fixed ? "/fixed" : ""}`);
  stick(id);
  $("buggy").setAttribute("aria-pressed", !fixed);
  $("fixed").setAttribute("aria-pressed", fixed);
  $("buggy").parentElement.classList.toggle("is-fixed", fixed);
  $("title").textContent = program.Title;
  $("about").textContent = program.About;
  worker.postMessage({ id, fixed });
}

const capital = (s) => s[0].toUpperCase() + s.slice(1);
const tries = (n) => `${n.toLocaleString("en")} ${n === 1 ? "try" : "tries"}`;
const plural = (n, word) => `${n.toLocaleString("en")} ${word}${n === 1 ? "" : "s"}`;

function showResult() {
  $("loading").hidden = true;
  $("main").hidden = false;
  const { Failure: failure, Executions: tried, All: all, Orders: orders } = result;

  $("search-title").textContent = failure ? `Found on try ${failure.Execution}` : "No bug in any order";
  $("smart").textContent = tries(tried);
  $("smart-text").textContent = failure ? "for Interleave to find it" : "for Interleave to rule it out";
  $("brute").textContent = `${result.AllComplete ? "" : "Over "}${tries(all)}`;
  $("smart-bar").style.width = `${(tried / Math.max(tried, all)) * 100}%`;
  $("brute-bar").style.width = `${(all / Math.max(tried, all)) * 100}%`;
  const names = result.Trace.at(-1).Goroutines.map((g) => g.Name);
  $("orders-title").textContent = "Orders it tried, one dot per step";
  $("orders").setAttribute("aria-label", `${plural(orders.length, "order")} shown, one row each, coloured by goroutine: ${names.join(", ")}`);
  $("orders").replaceChildren(...orders.map((o) =>
    el("div", { className: "order" },
      ...o.Goroutines.map((g) => el("i", { style: { "--c": color(g) } })),
      el("b", { className: o.Failed ? "bad" : "", textContent: o.Failed ? "fails" : "passes" }))));

  $("lesson-box").classList.toggle("is-fixed", fixed);
  $("lesson-title").textContent = fixed ? "The fix" : "Why it breaks";
  $("lesson").textContent = fixed ? program.Cure : program.Why;
  $("origin").hidden = !program.Link;
  $("origin-link").href = program.Link;
  $("command").textContent = `go run ./cmd/interleave ${fixed ? "-fixed " : ""}-replay ${result.Schedule} ${program.ID}`;
  $("scrub").max = result.Trace.length - 1;
  buildTrack();
  show(0);
  if (watching) { watching = false; play(); }
}

// The track: one lane per goroutine. A gopher moves along its lane when its
// goroutine runs, and one line joins the turns in order.
const LANE = 108, TOP = 92, FOOT = 56;
const y = (g) => TOP + g * LANE;

function buildTrack() {
  const trace = result.Trace, last = trace.length - 1;
  const people = trace[last].Goroutines;
  const gap = Math.max(46, ($("scroll").clientWidth - 90) / Math.max(last, 1));
  at = (i) => 34 + i * gap;
  const width = at(last) + 40, height = y(people.length - 1) + FOOT;
  $("track").style.width = `${width}px`;
  $("track").style.height = `${height}px`;
  $("names").replaceChildren(...people.map((p, g) =>
    el("div", { style: { height: `${LANE}px`, "margin-top": g ? "0" : `${TOP - LANE / 2}px` } },
      el("b", { textContent: p.Name, style: { "--c": color(g) } }))));

  const lines = svg("svg", { id: "lines", width, height, "aria-hidden": "true" });
  $("track").replaceChildren(lines,
    ...people.map((p, g) => el("div", { className: "walker" })),
    el("div", { className: "bubble", id: "bubble" }));
}

// The line from step i to the next: level at both ends, changing lane between.
function link(i) {
  const [a, b] = [result.Trace[i], result.Trace[i + 1]].map((e) => y(e.G));
  const [x0, x1] = [at(i), at(i + 1)], half = (x0 + x1) / 2;
  return a === b ? `M${x0} ${a}H${x1}` : `M${x0} ${a}C${half + 6} ${a} ${half - 6} ${b} ${x1} ${b}`;
}

function drawTrack() {
  const trace = result.Trace, last = trace.length - 1, event = trace[step];
  const lanes = trace[last].Goroutines.length;
  const width = at(last) + 40, height = y(lanes - 1) + FOOT;
  const marked = result.Failure ? result.Failure.Steps || [last] : [];
  const parts = [];
  const add = (...args) => parts.push(svg(...args));
  for (let g = 0; g < lanes; g++) add("line", { class: "lane", x1: 0, x2: width, y1: y(g), y2: y(g) });
  for (let i = 1; i < last; i++) {
    add("path", { class: i < step ? "path" : "path ahead", d: link(i), style: `--c:${color(trace[i + 1].G)}` });
  }
  if (step > 1) add("path", { class: "path glint", pathLength: 100, d: link(step - 1) });
  for (let i = 1; i <= last; i++) {
    const kind = `dot${i > step ? " ahead" : ""}${marked.includes(i) ? " marked" : ""}`;
    add("circle", { class: kind, cx: at(i), cy: y(trace[i].G), r: 7, style: `--c:${color(trace[i].G)}` });
    const hit = svg("rect", { class: "hit", x: at(i) - (at(1) - at(0)) / 2, y: 0, width: at(1) - at(0), height });
    hit.append(svg("title", {}, `${i}: ${trace[i].Goroutine} ${trace[i].Text}`));
    hit.onclick = () => { pause(); show(i); };
    parts.push(hit);
  }
  $("lines").replaceChildren(...parts);

  // Each gopher stands on the last step its goroutine took.
  document.querySelectorAll(".walker").forEach((walker, g) => {
    let i = step;
    while (i > 0 && trace[i].G !== g) i--;
    walker.style.transform = `translate(${at(i)}px, ${y(g)}px)`;
    walker.classList.toggle("active", step > 0 && g === event.G);
    const state = event.Goroutines[g]; // missing until the goroutine starts
    walker.hidden = !state;
    if (state) walker.replaceChildren(gopher(g, state.Status));
  });

  const bubble = $("bubble");
  bubble.hidden = step === 0;
  bubble.textContent = event.Text;
  bubble.classList.toggle("bad", step === last && Boolean(result.Failure));
  const size = bubble.offsetWidth;
  const left = Math.max(4, Math.min(at(step) - size / 2, width - size - 4));
  bubble.style.left = `${left}px`;
  bubble.style.top = `${y(event.G) - 72}px`;
  bubble.style.setProperty("--tail", `${at(step) - left}px`);

  const box = $("scroll");
  if (box.scrollWidth > box.clientWidth) box.scrollTo({ left: at(step) - box.clientWidth / 2, behavior: calm.matches ? "auto" : "smooth" });
}

const TOKENS = /(\/\/.*)|("(?:[^"\\]|\\.)*")|\b(break|case|chan|default|defer|else|for|func|go|if|range|return|select|struct|switch|type|var|nil|true|false|int|bool|string)\b|\b(\d+)\b|(\w+)(?=\()/g;

function highlight(text) {
  const out = [];
  let from = 0;
  for (const m of text.matchAll(TOKENS)) {
    out.push(text.slice(from, m.index), el("span", { className: "cskmf"[m.slice(1).findIndex(Boolean)], textContent: m[0] }));
    from = m.index + m[0].length;
  }
  out.push(text.slice(from) || (text ? "" : " "));
  return out;
}

function drawCode() {
  const event = result.Trace[step];
  const { Source, FirstLine } = fixed ? program.Fixed : program.Buggy;
  const standing = event.Goroutines.map((g, i) => ({ ...g, i })).filter((g) => g.Next);
  $("file").textContent = `${program.ID}_${fixed ? "fixed" : "buggy"}.go`;
  $("where").textContent = step > 0 ? `${event.Goroutine} ran line ${event.Line}` : "";
  $("code").replaceChildren(...Source.split("\n").map((text, i) => {
    const n = FirstLine + i;
    return el("div", { className: step > 0 && event.Line === n ? "current" : "" },
      el("span", { className: "at" }, ...standing.filter((g) => g.Line === n).map((g) => gopher(g.i, g.Status))),
      el("span", { className: "n", textContent: n }),
      el("code", {}, ...highlight(text)));
  }));
}

function drawState() {
  const event = result.Trace[step], before = result.Trace[step - 1];
  const words = {
    blocked: ["Blocked", (g) => `waiting to ${g.Next}`],
    ready: ["Ready", (g) => (g.Next ? `next: ${g.Next}` : "about to start")],
    failed: ["Failed", () => "stopped here"],
    done: ["Finished", () => "nothing left to do"],
  };
  $("goroutines").replaceChildren(...event.Goroutines.map((g, i) => {
    const [label, detail] = words[g.Status];
    return el("div", { className: "person" }, gopher(i, g.Status),
      el("div", {}, el("strong", { textContent: g.Name, style: { "--c": color(i) } }), el("small", { textContent: detail(g) })),
      el("span", { className: `chip ${g.Status}`, textContent: label }));
  }));
  $("objects").replaceChildren(...event.Objects.map((o, i) =>
    el("div", { className: `tile${before && before.Objects[i]?.Value !== o.Value ? " changed" : ""}` },
      el("small", { textContent: o.Name }), el("strong", { textContent: o.Value }))));
}

function show(i) {
  const last = result.Trace.length - 1;
  step = Math.max(0, Math.min(i, last));
  const event = result.Trace[step], failure = result.Failure, over = step === last;
  const now = $("now");
  now.className = `now${over ? (failure ? " bad" : " good") : ""}`;
  now.style.setProperty("--c", color(event.G));
  now.replaceChildren(...(step === 0
    ? [failure ? "This is the order that breaks it. Press play, or drag the slider." : "This is one of the orders. Press play, or drag the slider."]
    : [el("strong", { textContent: event.Goroutine }), ` ${event.Text}. `]));
  if (over) now.append(failure ? el("em", { textContent: `${capital(failure.Kind)}: ${failure.Message}.` }) : "Everything finished safely.");
  $("count").textContent = `Step ${step} of ${last}`;
  $("scrub").value = step;
  $("scrub").style.setProperty("--at", `${(step / last) * 100}%`);
  $("prev").disabled = step === 0;
  $("next").disabled = over;
  drawTrack();
  drawCode();
  drawState();
  if (over) pause();
}

function pause() {
  clearInterval(timer);
  timer = 0;
  $("play-icon").setAttribute("href", icon("play"));
  $("play").setAttribute("aria-label", "Play");
}

function play() {
  if (timer) return pause();
  if (step === result.Trace.length - 1) show(0);
  $("play-icon").setAttribute("href", icon("pause"));
  $("play").setAttribute("aria-label", "Pause");
  timer = setInterval(() => show(step + 1), Number($("speed").value));
}

const go = (i) => { pause(); show(i); };
$("prev").onclick = () => go(step - 1);
$("next").onclick = () => go(step + 1);
$("play").onclick = play;
$("scrub").oninput = (e) => go(Number(e.target.value));
$("speed").onchange = () => { if (timer) { pause(); play(); } };
$("buggy").onclick = () => open(program.ID, false);
$("fixed").onclick = () => open(program.ID, true);
$("another").onclick = () => watch(programs[(programs.indexOf(program) + 1) % programs.length].ID);

function watch(id) {
  stopTour();
  watching = true;
  open(id, false);
  $("player").scrollIntoView();
}

// The sticker sheet beside the list. Each sticker is a drawing, its left, top
// and width as a percentage of the sheet, and its tilt in degrees.
const STICKERS = {
  bank: [["blue", 4, 14, 44, -7], ["gold", 52, 20, 42, 8], ["p-note", 29, 62, 42, -6]],
  counter: [["gold", 6, 8, 40, -9], ["blue", 54, 12, 40, 7], ["p-tally", 32, 54, 38, 5]],
  philosophers: [["blue", 0, 6, 36, -9], ["gold", 33, 0, 36, 2], ["lilac", 65, 7, 35, 9], ["p-plate", 24, 50, 54, -3], ["p-fork", 72, 56, 24, 16], ["p-fork", 4, 56, 24, -14]],
  timeout: [["asleep", 10, 22, 56, -6], ["p-zzz", 60, 4, 28, 6], ["p-clock", 58, 52, 36, 9]],
  readlock: [["asleep", 2, 10, 42, -8], ["gold", 56, 14, 42, 8], ["p-padlock", 31, 54, 38, -4]],
  waitgroup: [["gold", 2, 24, 44, -10], ["p-letter", 36, 62, 32, 8], ["blue", 58, 26, 38, 6], ["p-sign", 48, 2, 38, -4]],
  close: [["blue", 2, 8, 44, -8], ["dizzy", 54, 14, 42, 9], ["p-plug", 28, 58, 44, -8]],
  kubelet: [["asleep", 2, 6, 40, -8], ["drowsy", 58, 10, 40, 8], ["p-tray", 8, 56, 42, -5], ["p-padlock", 58, 60, 32, 7]],
};
const GOPHERS = { blue: [1, ""], gold: [2, ""], lilac: [3, ""], asleep: [1, "blocked"], drowsy: [2, "blocked"], dizzy: [2, "failed"] };
let sheet = "";

function stick(id) {
  [...$("programs").children].forEach((row, i) => row.classList.toggle("on", programs[i].ID === id));
  $("caption").textContent = programs.find((p) => p.ID === id)?.About || "";
  if (id === sheet) return;
  sheet = id;
  $("sheet").replaceChildren(...STICKERS[id].map(([name, x, y, size, tilt], i) => {
    let art = GOPHERS[name] && gopher(...GOPHERS[name]);
    if (!art) {
      art = svg("svg", { viewBox: "0 0 100 100" });
      art.append(svg("use", { href: `#${name}` }));
    }
    const node = el("div", { className: "sticker", style: { left: `${x}%`, top: `${y}%`, width: `${size}%`, "--tilt": `${tilt}deg`, "--i": i } }, art);
    node.onpointerdown = (e) => drag(e, node);
    return node;
  }));
}

function drag(e, node) {
  stopTour();
  e.preventDefault();
  node.setPointerCapture(e.pointerId);
  const [x, y] = [e.clientX - (node.dx || 0), e.clientY - (node.dy || 0)];
  $("sheet").append(node); // on top of the others
  node.classList.add("held");
  node.onpointermove = (m) => {
    [node.dx, node.dy] = [m.clientX - x, m.clientY - y];
    node.style.translate = `${node.dx}px ${node.dy}px`;
  };
  node.onpointerup = node.onpointercancel = () => {
    node.classList.remove("held");
    node.onpointermove = null;
  };
}

// The tour shows each bug's stickers in turn until someone takes over.
let tour = 0;

function startTour() {
  $("programs").classList.add("touring");
  tour = setInterval(() => {
    if (document.hidden) return;
    stick(programs[(programs.findIndex((p) => p.ID === sheet) + 1) % programs.length].ID);
  }, 4000);
  showTour();
}

function stopTour() {
  clearInterval(tour);
  tour = 0;
  $("programs").classList.remove("touring");
  showTour();
}

function showTour() {
  $("tour-icon").setAttribute("href", icon(tour ? "pause" : "play"));
  $("tour-text").textContent = tour ? "Pause" : "Play";
}

function preview(id) {
  stopTour();
  stick(id);
}
$("tour").onclick = () => (tour ? stopTour() : startTour());
showTour();
stick("bank"); // something to look at while the engine loads

$("copy").onclick = async () => {
  let copied = true;
  try { await navigator.clipboard.writeText($("command").textContent); } catch { copied = false; }
  $("copy-text").textContent = copied ? "Copied" : "Select it";
  $("copy-icon").setAttribute("href", icon(copied ? "check" : "copy"));
  setTimeout(() => { $("copy-text").textContent = "Copy"; $("copy-icon").setAttribute("href", icon("copy")); }, 1600);
};
let drawnWidth = 0;
new ResizeObserver(([{ contentRect }]) => {
  if (!result || contentRect.width === drawnWidth) return;
  drawnWidth = contentRect.width;
  requestAnimationFrame(() => { buildTrack(); drawTrack(); });
}).observe($("scroll"));
document.addEventListener("keydown", (e) => {
  if (!result || e.ctrlKey || e.metaKey || e.altKey || e.target.closest("input, select, #code, #scroll")) return;
  if (e.key === "ArrowRight") go(step + 1);
  else if (e.key === "ArrowLeft") go(step - 1);
  else return;
  e.preventDefault();
});
