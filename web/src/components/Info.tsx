import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";

const WIDTH = 360;
const GAP = 8;

/**
 * An (i) with a message. It opens on hover, on focus and on a tap; Escape closes
 * it and nothing else. The message describes the button, so a screen reader
 * reads it with the button; `label` names the button where the title alone does
 * not say what it is about. On a phone it opens under the line it stands in,
 * which must wrap (`.info-tip` in styles.css).
 */
export function Info({ title, label = title, children }: { title: string; label?: string; children: ReactNode }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  // Opened by a press, it stays when the pointer leaves.
  const kept = useRef(false);
  const button = useRef<HTMLButtonElement>(null);
  const tip = useRef<HTMLDivElement>(null);
  const close = () => {
    kept.current = false;
    setOpen(false);
  };

  // Above the button, or below it where there is no room: the list it stands in
  // would cut it off, so it is placed on the screen.
  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const at = button.current!.getBoundingClientRect();
      const box = tip.current!;
      const left = Math.max(GAP, Math.min(at.left - 120, window.innerWidth - WIDTH - GAP));
      const above = at.top - box.offsetHeight - GAP;
      box.style.left = `${left}px`;
      box.style.top = `${above >= GAP ? above : at.bottom + GAP}px`;
    };
    place();
    window.addEventListener("scroll", place, true);
    window.addEventListener("resize", place);
    return () => {
      window.removeEventListener("scroll", place, true);
      window.removeEventListener("resize", place);
    };
  }, [open]);

  // Before the window it is in sees the key, wherever the focus is.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      close();
    };
    document.addEventListener("keydown", onKey, true);
    return () => document.removeEventListener("keydown", onKey, true);
  }, [open]);

  return (
    <span className="info" onMouseEnter={() => setOpen(true)} onMouseLeave={() => !kept.current && setOpen(false)}>
      <button
        ref={button}
        type="button"
        className="info-button"
        aria-label={label}
        aria-expanded={open}
        aria-describedby={id}
        onFocus={() => setOpen(true)}
        onBlur={close}
        // The focus moves with the click, not before: another message closes only
        // then, and what stands under it does not move away from the finger.
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => {
          // The pointer or the focus opened it already: the first press keeps it.
          if (open && kept.current) return close();
          kept.current = true;
          button.current!.focus();
          setOpen(true);
        }}
      >
        <span aria-hidden="true">i</span>
      </button>
      <div ref={tip} id={id} role="tooltip" className="info-tip small" hidden={!open}>
        <strong>{title}</strong>
        {children}
      </div>
    </span>
  );
}
