// One device of the demo: the real web UI, which asks the pretend server
// instead of a real one. The page around it (stage.ts) holds that server, so
// both people see the same runs.
import { HashRouter } from "react-router";
import { NEWS } from "../news";
import type { Person } from "./data";
import { DemoServer } from "./server";

declare global {
  interface Window {
    demo?: DemoServer;
  }
}

const who: Person = new URLSearchParams(location.search).get("who") === "maria" ? "maria" : "olena";
const server = window.parent.demo ?? (window.demo = new DemoServer());

const realFetch = window.fetch.bind(window);
window.fetch = async (input, init) => {
  const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
  const path = url.replace(location.origin, "");
  if (!/^\/(api|healthz)\b/.test(path)) return realFetch(input, init);
  // Signing out would leave the demo: it starts the device again instead.
  if (path === "/api/auth/logout") {
    location.replace(location.pathname + location.search);
    return new Promise<Response>(() => {});
  }
  // A moment, as a real answer takes one.
  await new Promise((done) => setTimeout(done, 60 + Math.random() * 90));
  const answer = server.answer(who, init?.method ?? "GET", path, init?.body as string | undefined);
  return new Response(answer.body === undefined ? null : JSON.stringify(answer.body), { status: answer.status, headers: { "Content-Type": "application/json" } });
};

/** What the web UI uses of an EventSource, fed by the pretend server. */
class DemoEvents extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readyState = DemoEvents.OPEN;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  close: () => void;
  constructor(url: string) {
    super();
    let stop = () => {};
    const timer = setTimeout(() => {
      this.onopen?.();
      stop = server.listen(url, (event, data) => this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(data) })));
    }, 40);
    this.close = () => {
      clearTimeout(timer);
      this.readyState = DemoEvents.CLOSED;
      stop();
    };
  }
}
window.EventSource = DemoEvents as unknown as typeof EventSource;
// The web UI asks for new runs every few seconds, and at once when a person
// comes back to its tab. A visitor watches both screens, so each change counts
// as coming back.
server.listen("changes", () => window.dispatchEvent(new Event("visibilitychange")));

// The guide for a new server and "What's new" are not for a visitor.
try {
  localStorage.setItem("machinarchy.guide", "off");
  for (const id of [1, 2]) localStorage.setItem(`machinarchy.news.${id}`, NEWS.id);
} catch {
  // Without storage they are shown.
}

const { start } = await import("../start");
start(HashRouter);
