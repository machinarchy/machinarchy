import { useEffect, useRef, useState } from "react";
import { Icon } from "./Icon";

/** A button that copies, with what it did or what comes next beside it. */
export function CopyButton({ text, label = "Copy", primary, copied, children }: { text: string; label?: string; primary?: boolean; copied?: string; children?: string }) {
  const [done, setDone] = useState<boolean>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  // The clipboard exists only over HTTPS or on localhost.
  const copy = () =>
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(text))
      .then(
        () => {
          setDone(true);
          clearTimeout(timer.current);
          timer.current = setTimeout(() => setDone(undefined), 4000);
        },
        () => setDone(false),
      );
  return (
    <div className="get-act">
      <button type="button" className={primary ? "btn btn-primary" : "btn"} onClick={() => void copy()}>
        <Icon name={done ? "check" : "copy"} size={16} />
        {done ? "Copied" : label}
      </button>
      <span className="small muted" role="status">
        {done === false ? "Couldn't copy. Select the text instead." : done && copied ? copied : children}
      </span>
    </div>
  );
}
