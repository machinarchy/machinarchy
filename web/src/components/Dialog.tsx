import { useEffect, useRef, type ReactNode } from "react";

// A modal surface: focus moves in, Tab stays in, Escape closes, and focus
// goes back where it was.
export function Dialog({
  label,
  className,
  onClose,
  children,
}: {
  label: string;
  className: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    const first = box.current?.querySelector<HTMLElement>("[data-autofocus]") ?? box.current;
    first?.focus();
    return () => before?.focus();
  }, []);

  // Content that goes away takes the focus with it (a submitted form), and
  // Escape and the Tab loop only work with the focus inside.
  useEffect(() => {
    if (document.activeElement === document.body) box.current?.focus();
  });

  return (
    // A press beside it must not move the focus away from where closing put it.
    <div
      className="scrim"
      onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        e.preventDefault();
        onClose();
      }}
    >
      <div
        ref={box}
        className={className}
        role="dialog"
        aria-modal="true"
        aria-label={label}
        tabIndex={-1}
        onKeyDown={(e) => {
          if (e.key === "Escape") onClose();
          if (e.key !== "Tab") return;
          const items = [...(box.current?.querySelectorAll<HTMLElement>("a[href],button,input,select,textarea") ?? [])].filter(
            (el) => !el.hasAttribute("disabled"),
          );
          const [first, last] = [items[0], items[items.length - 1]];
          if (e.shiftKey && document.activeElement === first) {
            e.preventDefault();
            last?.focus();
          } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault();
            first?.focus();
          }
        }}
      >
        {children}
      </div>
    </div>
  );
}
