"use strict";

const $ = (id) => document.getElementById(id);
const worker = new Worker("worker.js");

let programs = [];
let program, fixed = false;
let result = null;
let step = 0;
let timer = 0;

const color = (g) => `var(--g${g % 4})`;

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

worker.onerror = () => fail("The engine could not start.");
worker.onmessage = ({ data }) => {
  if (data.error) return fail(data.error);
  if (data.programs) {
    programs = data.programs;
    for (const p of programs) {
      $("programs").append(el("button", { type: "button", textContent: p.Title, onclick: () => open(p.ID, false) }));
    }
    const [id, version] = location.hash.slice(1).split("/");
    open(programs.some((p) => p.ID === id) ? id : programs[0].ID, version === "fixed");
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
  [...$("programs").children].forEach((b, i) => b.setAttribute("aria-pressed", programs[i] === program));
  $("buggy").setAttribute("aria-pressed", !fixed);
  $("fixed").setAttribute("aria-pressed", fixed);
  $("title").textContent = program.Title;
  $("about").textContent = program.About;
  worker.postMessage({ id, fixed });
}

const plural = (n, word) => `${n.toLocaleString("en")} ${word}${n === 1 ? "" : "s"}`;

function showResult() {
  $("loading").hidden = true;
  $("main").hidden = false;
  const { Failure: failure, Executions: tried, All: all, AllFailed: bad, Orders: orders } = result;

  $("verdict").className = failure ? "bad" : "good";
  $("verdict").textContent = failure
    ? `Bug found on try ${failure.Execution}: ${failure.Kind}.`
    : `No bug. ${plural(tried, "order")} covered every possible result.`;
  const atLeast = result.AllComplete ? "" : "more than ";
  $("brute").textContent = failure
    ? `Trying everything would take ${atLeast}${plural(all, "order")}, and ${bad === all ? "all" : bad.toLocaleString("en")} of them ${bad === 1 ? "fails" : "fail"}.`
    : `Trying everything would take ${atLeast}${plural(all, "order")}. The rest only repeat these results.`;

  const names = result.Trace.at(-1).Goroutines.map((g) => g.Name);
  $("orders").setAttribute("aria-label", `${plural(orders.length, "order")} shown, one row each, coloured by goroutine: ${names.join(", ")}`);
  $("orders").replaceChildren(...orders.map((o, i) =>
    el("div", { className: "order", style: { "--i": Math.min(i, 12) } },
      ...o.Goroutines.map((g) => el("i", { style: { "--c": color(g) } })),
      ...(o.Failed ? [el("b", { textContent: "fails" })] : []))));

  $("replay-title").textContent = failure ? "The order that breaks it" : "One of the orders";
  $("lesson-title").textContent = fixed ? "The fix" : "Why it breaks";
  $("lesson").textContent = fixed ? program.Cure : program.Why;
  show(0);
}

// The timeline: one lane per goroutine, and a single line that shows which of
// them had its turn.
const LANE = 40, STEP = 40, TOP = 28, FOOT = 26;

function drawWeave() {
  const trace = result.Trace, last = trace.length - 1;
  const names = trace[last].Goroutines.map((g) => g.Name);
  const left = 24 + 8 * Math.max(...names.map((n) => n.length));
  const x = (i) => left + (i - 0.5) * STEP, y = (g) => TOP + g * LANE;
  const width = left + last * STEP + 12, height = TOP + (names.length - 1) * LANE + FOOT + 14;
  const root = $("weave");
  root.setAttribute("width", width);
  root.setAttribute("height", height);
  root.setAttribute("aria-label", `Timeline of ${last} steps. Step ${step} is selected.`);
  root.replaceChildren();
  const add = (...args) => root.append(svg(...args));

  if (step > 0) add("rect", { class: "column", x: x(step) - STEP / 2, y: 0, width: STEP, height });
  names.forEach((name, g) => {
    add("text", { x: 12, y: y(g) + 5, style: `--c:${color(g)}` }, name);
    add("line", { class: "lane", x1: left, x2: width - 12, y1: y(g), y2: y(g) });
  });
  const line = (from, to) => trace.slice(from, to + 1).map((e, i) => `${x(from + i)},${y(e.G)}`).join(" ");
  if (step < last) add("polyline", { class: "path ahead", points: line(Math.max(step, 1), last) });
  if (step > 1) add("polyline", { class: "path", points: line(1, step) });
  const marked = result.Failure ? result.Failure.Steps || [last] : [];
  for (let i = 1; i <= last; i++) {
    add("circle", { class: i > step ? "dot ahead" : "dot", cx: x(i), cy: y(trace[i].G), r: 7, style: `--c:${color(trace[i].G)}` });
    if (marked.includes(i)) add("circle", { class: "ring", cx: x(i), cy: y(trace[i].G), r: 12 });
    add("text", { x: x(i), y: height - 8, "text-anchor": "middle" }, String(i));
    const hit = svg("rect", { class: "hit", x: x(i) - STEP / 2, y: 0, width: STEP, height });
    hit.append(svg("title", {}, `${i}: ${trace[i].Goroutine} ${trace[i].Text}`));
    hit.onclick = () => { pause(); show(i); };
    root.append(hit);
  }
  const box = $("scroll");
  if (step === 0) box.scrollLeft = 0;
  else if (x(step) + STEP > box.scrollLeft + box.clientWidth) box.scrollLeft = x(step) - box.clientWidth / 2;
  else if (x(step) - STEP - left < box.scrollLeft) box.scrollLeft = x(step) - STEP - left;
}

function drawCode() {
  const event = result.Trace[step];
  const { Source, FirstLine } = fixed ? program.Fixed : program.Buggy;
  const standing = event.Goroutines.map((g, i) => ({ ...g, i })).filter((g) => g.Next);
  $("code").replaceChildren(...Source.split("\n").map((text, i) => {
    const n = FirstLine + i;
    return el("div", { className: step > 0 && event.Line === n ? "current" : "" },
      el("span", { className: "at" }, ...standing.filter((g) => g.Line === n).map((g) =>
        el("i", { title: `${g.Name} is here`, style: { "--c": color(g.i) } }))),
      el("span", { className: "n", textContent: n }),
      el("code", { textContent: text || " " }));
  }));
}

function drawState() {
  const event = result.Trace[step], before = result.Trace[step - 1];
  const ends = { blocked: (g) => `blocked, waiting to ${g.Next}`, ready: (g) => (g.Next ? `next: ${g.Next}` : "ready"), failed: () => "failed", done: () => "finished" };
  $("goroutines").replaceChildren(...event.Goroutines.map((g, i) =>
    el("tr", {}, el("th", { scope: "row", textContent: g.Name, style: { "--c": color(i) } }),
      el("td", { className: g.Status, textContent: ends[g.Status](g) }))));
  $("objects").replaceChildren(...event.Objects.map((o, i) =>
    el("tr", {}, el("th", { scope: "row", textContent: o.Name }),
      el("td", { className: before && before.Objects[i]?.Value !== o.Value ? "changed" : "", textContent: o.Value }))));
}

function show(i) {
  const last = result.Trace.length - 1;
  step = Math.max(0, Math.min(i, last));
  const event = result.Trace[step], failure = result.Failure;
  $("now").style.setProperty("--c", color(event.G));
  $("now").replaceChildren(...(step === 0
    ? [`${plural(last, "step")}. Press Next or Play, or pick a step below.`]
    : [`Step ${step} of ${last}: `, el("strong", { textContent: event.Goroutine }), ` ${event.Text}. `]));
  if (step === last && failure) {
    $("now").append(el("em", { textContent: `${failure.Kind[0].toUpperCase()}${failure.Kind.slice(1)}: ${failure.Message}.` }));
  }
  $("prev").disabled = step === 0;
  $("next").disabled = step === last;
  drawWeave();
  drawCode();
  drawState();
  if (step === last) pause();
}

function pause() {
  clearInterval(timer);
  timer = 0;
  $("play").textContent = "Play";
}

function play() {
  if (timer) return pause();
  if (step === result.Trace.length - 1) show(0);
  $("play").textContent = "Pause";
  timer = setInterval(() => show(step + 1), 900);
}

$("prev").onclick = () => { pause(); show(step - 1); };
$("next").onclick = () => { pause(); show(step + 1); };
$("play").onclick = play;
$("buggy").onclick = () => open(program.ID, false);
$("fixed").onclick = () => open(program.ID, true);
document.addEventListener("keydown", (e) => {
  if (!result || e.ctrlKey || e.metaKey || e.altKey || document.activeElement === $("code")) return;
  if (e.key === "ArrowRight") { pause(); show(step + 1); }
  else if (e.key === "ArrowLeft") { pause(); show(step - 1); }
  else return;
  e.preventDefault();
});
