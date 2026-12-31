import type { ReactNode } from "react";
import { Dialog } from "./Dialog";
import { Icon } from "./Icon";

/** The keys that work, opened with ?. A new key of the frame or of a list belongs here too. */
export function Keys({ phone, onClose }: { phone: boolean; onClose: () => void }) {
  const title = "Keys that work here";
  return (
    <Dialog label={title} className="modal" onClose={onClose}>
      <header className="modal-head">
        <h2 className="heading">{title}</h2>
        <button type="button" className="icon-button" aria-label="Close" data-autofocus onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <Group name="On every page">
        <Key keys={<><kbd>⌘ K</kbd> or <kbd>Ctrl K</kbd></>}>Search or jump to a host, a run or a page</Key>
        {!phone && <Key keys={<kbd>[</kbd>}>Make the menu narrow, or wide again</Key>}
        <Key keys={<kbd>Esc</kbd>}>Close a window or a menu</Key>
        <Key keys={<kbd>?</kbd>}>Show these keys</Key>
      </Group>
      <Group name="In the search and in lists that open">
        <Key keys={<><kbd>↑</kbd> <kbd>↓</kbd></>}>Move, also between the hosts of a run</Key>
        <Key keys={<kbd>Enter</kbd>}>Open or choose</Key>
      </Group>
      <Group name="In the output of a run, after Find">
        <Key keys={<kbd>Enter</kbd>}>The next match</Key>
        <Key keys={<kbd>Shift Enter</kbd>}>The match before it</Key>
      </Group>
      <p className="small muted">{phone ? "In a field, ? is only typed." : "In a field, [ and ? are only typed."}</p>
    </Dialog>
  );
}

function Group({ name, children }: { name: string; children: ReactNode }) {
  return (
    <section className="keys">
      <h3 className="label">{name}</h3>
      <dl>{children}</dl>
    </section>
  );
}

function Key({ keys, children }: { keys: ReactNode; children: string }) {
  return (
    <div>
      <dt>{keys}</dt>
      <dd>{children}</dd>
    </div>
  );
}
