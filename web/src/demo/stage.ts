// The page of the demo: olena at her desk, beside her maria's phone or a machine
// that stopped answering, and the pretend server they all use. The steps above
// follow what the visitor does.
import "@fontsource/chakra-petch/600.css";
import "@fontsource/figtree/400.css";
import "@fontsource/figtree/600.css";
import "@fontsource/martian-mono/400.css";
import "../../../docs/brand/tokens.css";
import { brokenHost, buildKey, type Person, type Run } from "./data";
import { DemoServer, type Step } from "./server";
import "./stage.css";

const find = <T extends HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
const all = <T extends HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];

type Name = "ask" | "fix";
interface Story {
  steps: { title: string; text: string }[];
  /** Stands in the place of the last step when all are done, with a button to the other story. */
  after: { title: string; text: string; next: Name };
  /** How many steps are done once this has happened. */
  reaches: Partial<Record<Step, number>>;
  /** The run that ends the story, among all that finish. */
  ends: (run: Run) => boolean;
  /** The device beside olena's, and what the two are called where only one has room. */
  beside: "phone" | "machine";
  tabs: [name: string, does: string][];
}

const stories: Record<Name, Story> = {
  ask: {
    steps: [
      { title: "Ask", text: "Type `web` in the filter, tick the three hosts and press Run on 3 hosts. In the window pick `restart-service`, then press Ask for approval." },
      { title: "It waits", text: "The rules ask for a second person, so nothing has run yet." },
      { title: "Say yes", text: "As maria, open the bell, press Review and approve it." },
      { title: "It runs", text: "Both see the result. The page of the run keeps who asked and who agreed." },
    ],
    after: { title: "Done", text: `More to try: run \`df -h\`, or check the key of \`build-01\` (it ends with \`${buildKey.slice(-8)}\`).`, next: "fix" },
    reaches: { asked: 2, approved: 3, finished: 4 },
    ends: () => true,
    beside: "phone",
    tabs: [
      ["olena", "asks"],
      ["maria", "says yes"],
    ],
  },
  fix: {
    steps: [
      { title: "Open it", text: `\`${brokenHost}\` needs you: it refused the connection. Press its name. Its page says why, and what to do next.` },
      { title: "Start SSH", text: "Nothing reaches this server from outside now, so go to the machine itself. The command is typed already: press Enter." },
      { title: "Check again", text: "Back in the browser, press Check again. It tests one step after the other." },
      { title: "Catch up", text: "A run missed this server. Open the first one under Last runs and press Retry failed hosts." },
    ],
    after: { title: "Done", text: "The server is back, and the run that missed it has reached every host.", next: "ask" },
    reaches: { opened: 1, repaired: 2, checked: 3, finished: 4 },
    ends: (run) => !!run.spec?.retryOf,
    beside: "machine",
    tabs: [
      ["olena's browser", ""],
      ["The machine", ""],
    ],
  },
};

let story: Story;
let at = 0;

/** Text between backticks is typed or read on a machine. */
const words = (text: string) =>
  text.split("`").map((part, odd) => {
    const piece = document.createElement(odd % 2 ? "code" : "span");
    piece.textContent = part;
    return piece;
  });

function showSteps() {
  const last = story.steps.length - 1;
  find("#steps").replaceChildren(
    ...story.steps.map((step, number) => {
      const done = at > last && number === last;
      const { title, text } = done ? story.after : step;
      const item = document.createElement("li");
      item.className = number === Math.min(at, last) ? "now" : number < at ? "done" : "";
      if (item.className === "now") item.setAttribute("aria-current", "step");
      const head = document.createElement("b");
      head.textContent = title;
      const body = document.createElement("p");
      body.append(...words(text));
      if (done) {
        const { next } = story.after;
        const button = document.createElement("button");
        button.type = "button";
        button.textContent = `Next: ${find(`[data-story="${next}"]`).textContent!.toLowerCase()}`;
        button.addEventListener("click", () => begin(next));
        body.append(" ", button);
      }
      item.append(head, body);
      return item;
    }),
  );
  find("#machine .note").hidden = at > last;
  find("#machine .rivet").hidden = at <= last;
}

/** A yellow word beside the screen where something waits for the visitor. */
function count() {
  const asked = story.beside === "phone" ? window.demo!.waitingFor("maria") : 0;
  const says = {
    "#tab-first": story.beside === "machine" && at === 2 ? "next" : "",
    "#tab-second": asked ? `${asked} waiting` : story.beside === "machine" && at === 1 ? "next" : "",
    "#phone .who": asked ? `${asked} waiting` : "",
  };
  for (const [place, text] of Object.entries(says)) {
    const badge = find(`${place} .count`);
    badge.hidden = !text;
    badge.textContent = text;
  }
}

function onStep(step: Step, _by?: Person, run?: Run) {
  const to = story.reaches[step] ?? 0;
  const ends = step !== "finished" || (at === to - 1 && !!run && story.ends(run));
  if (to > at && ends) {
    at = to;
    showSteps();
  }
  if (step === "asked") {
    const phone = find("#phone");
    phone.classList.remove("calls");
    void phone.offsetWidth;
    phone.classList.add("calls");
  }
  // The server says it before the run is in its list.
  setTimeout(count);
}

function begin(name: Name) {
  window.demo?.stop();
  story = stories[name];
  at = 0;
  window.demo = new DemoServer(onStep);
  // An address of its own, so that a page can lead to one of the two.
  history.replaceState(null, "", location.pathname + location.search + (name === "ask" ? "" : `#${name}`));
  for (const button of all("[data-story]")) button.setAttribute("aria-pressed", String(button.dataset.story === name));
  for (const device of ["phone", "machine"]) find(`#${device}`).hidden = device !== story.beside;
  find("#tab-second").setAttribute("aria-controls", story.beside);
  ["#tab-first", "#tab-second"].forEach((tab, i) => {
    [find(`${tab} b`).textContent, find(`${tab} span`).textContent] = story.tabs[i];
  });
  for (const frame of all<HTMLIFrameElement>("iframe")) {
    const used = frame.dataset.who === "olena" || story.beside === "phone";
    frame.src = used ? `./app.html?who=${frame.dataset.who}&${Date.now()}` : "about:blank";
  }
  machine(false);
  showSteps();
  count();
  show("first");
}

/** The screen of the machine, before and after SSH runs again. */
function machine(runs: boolean) {
  const prompt = `${brokenHost}$ `;
  const typed = "sudo systemctl enable --now ssh";
  const before = `Ubuntu 24.04.1 LTS ${brokenHost} tty1\n\n${prompt}systemctl is-active ssh\ninactive\n${prompt}${typed}`;
  find("#machine pre").textContent = runs ? `${before}\n${prompt}systemctl is-active ssh\nactive\n${prompt}` : before;
  find("#enter").hidden = runs;
  find("#back").hidden = !runs;
}

/** Shows one of the two, where there is no room for both. */
function show(which: "first" | "second") {
  find(".stage").dataset.shown = which;
  find("#tab-first").setAttribute("aria-selected", String(which === "first"));
  find("#tab-second").setAttribute("aria-selected", String(which === "second"));
  fit();
}

// The desk is drawn at least 1040 px wide and the phone 390, then both are
// made smaller to fit, so each shows the layout of its own size.
function fit() {
  const stage = find(".stage");
  const small = window.innerWidth <= 560;
  // 18 is the edge of the phone.
  const inside = stage.clientHeight - (window.innerWidth > 1080 ? 36 + 30 : 26) - 18;
  const phone = find("#phone .case");
  if (!small) {
    const tall = Math.max(640, Math.min(740, inside));
    const scale = Math.min(1, inside / tall);
    phone.style.width = `${Math.round(390 * scale) + 18}px`;
    phone.style.height = `${Math.round(tall * scale) + 18}px`;
  }
  for (const [selector, least] of [["#desk .case", small ? 0 : 1040], ["#phone .case", small ? 0 : 390]] as const) {
    const box = find(selector);
    if (!box.clientWidth) continue;
    let by = Math.min(1, box.clientWidth / (least || box.clientWidth));
    // The side bar of the app stands still from 780 px on.
    if (least === 1040 && box.clientHeight / by < 780) by = Math.max(0.8, Math.min(by, box.clientHeight / 780));
    const width = least === 390 ? 390 : box.clientWidth / by;
    if (least === 390) by = box.clientWidth / 390;
    const frame = box.firstElementChild as HTMLIFrameElement;
    frame.style.width = `${width}px`;
    frame.style.height = `${box.clientHeight / by}px`;
    frame.style.transform = by === 1 ? "none" : `scale(${by})`;
  }
}

const light = window.matchMedia("(prefers-color-scheme: light)");
const paint = () => {
  if (light.matches) document.documentElement.dataset.theme = "light";
  else delete document.documentElement.dataset.theme;
};
light.addEventListener("change", paint);
paint();
const asked = (): Name => (location.hash === "#fix" ? "fix" : "ask");
find("#again").addEventListener("click", () => begin(asked()));
for (const button of all("[data-story]")) button.addEventListener("click", () => begin(button.dataset.story as Name));
window.addEventListener("hashchange", () => begin(asked()));
find("#tab-first").addEventListener("click", () => show("first"));
find("#tab-second").addEventListener("click", () => show("second"));
find("#enter").addEventListener("click", () => {
  machine(true);
  window.demo!.startSsh();
});
find("#back").addEventListener("click", () => show("first"));
new ResizeObserver(fit).observe(find(".stage"));
begin(asked());
