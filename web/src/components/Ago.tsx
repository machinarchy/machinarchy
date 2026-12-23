import { ago } from "../status";

// "12 min ago", with the exact time on hover (title), on focus (styles.css) and
// for a screen reader. Inside a link or button pass focusable={false}: the
// link's focus shows the time, and a control holds no second tab stop.
export function Ago({ at, focusable = true }: { at: string | undefined; focusable?: boolean }) {
  if (!at) return <>{ago(at)}</>;
  // With the zone, so that it can be compared with a server log.
  const exact = new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "long" });
  return (
    <time className="ago" dateTime={at} title={exact} data-exact={exact} tabIndex={focusable ? 0 : undefined}>
      {ago(at)}
      <span className="sr">, {exact}</span>
    </time>
  );
}
