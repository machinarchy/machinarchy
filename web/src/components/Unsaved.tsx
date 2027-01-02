import { useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { UNSAFE_NavigationContext as NavigationContext, useLocation } from "react-router";
import { Dialog } from "./Dialog";

/** The place of the open page in the browser's history, as the router numbers it. */
const place = () => (window.history.state as { idx?: number } | null)?.idx;

// Back is heard here first, and the router does not hear of it while a form asks.
// Browsers call the listeners of the window in the order they came, also those
// with `capture`, so this one is there before the router starts.
const asking: ((event: PopStateEvent) => void)[] = [];
window.addEventListener("popstate", (event) => asking.at(-1)?.(event));

/**
 * Asks before a form with something typed in it is lost: when it is closed, at
 * every link and at Back. A reload or a closed tab is asked about by the browser.
 * What was typed is kept nowhere but in the form itself.
 *
 *     const unsaved = useUnsaved(name !== "", onClose);
 *     <><Dialog onClose={unsaved.close}>…</Dialog>{unsaved.question}</>
 *
 * The question stands beside the window of the form, never in it: Escape would
 * reach both. Call saved() right before the form goes away by itself.
 */
export function useUnsaved(changed: boolean, onClose?: () => void): { close: () => void; saved: () => void; question: ReactNode } {
  const { navigator } = useContext(NavigationContext);
  const location = useLocation();
  // What goes on once the person says so.
  const [leave, setLeave] = useState<{ go: () => void } | null>(null);
  const off = useRef(false);
  const closing = useRef(onClose);
  useEffect(() => {
    closing.current = onClose;
  });
  // A form that is still there after the page changed is guarded again.
  useEffect(() => {
    off.current = false;
  }, [location]);

  useEffect(() => {
    if (!changed) return;
    const ask = (go: () => void) =>
      setLeave({
        go: () => {
          closing.current?.();
          go();
        },
      });

    // The router has a way to block only for routes that are declared as data.
    // Links and navigate() all end in these three.
    const before = { push: navigator.push, replace: navigator.replace, go: navigator.go };
    let armed = true;
    const guard =
      <A extends unknown[]>(way: (...to: A) => void) =>
      (...to: A) =>
        armed && !off.current ? ask(() => way(...to)) : way(...to);
    const mine: typeof before = { push: guard(before.push), replace: guard(before.replace), go: guard(before.go) };
    Object.assign(navigator, mine);

    // Back has happened when it is told: go forward again, then ask.
    const here = place();
    let returning = false;
    const onPop = (event: PopStateEvent) => {
      if (off.current) return;
      event.stopImmediatePropagation();
      if (returning) {
        returning = false;
        return;
      }
      const there = place();
      const back = here !== undefined && there !== undefined && there !== here ? there - here : -1;
      returning = true;
      window.history.go(-back);
      ask(() => window.history.go(back));
    };
    const onUnload = (event: BeforeUnloadEvent) => event.preventDefault();
    asking.push(onPop);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      // Another form may have put its own on top; then ours only passes on.
      for (const way of ["push", "replace", "go"] as const) {
        if (navigator[way] === mine[way]) Object.assign(navigator, { [way]: before[way] });
      }
      armed = false;
      asking.splice(asking.indexOf(onPop), 1);
      window.removeEventListener("beforeunload", onUnload);
    };
  }, [changed, navigator, location]);

  return {
    close: () => (changed ? setLeave({ go: () => onClose?.() }) : onClose?.()),
    saved: () => {
      off.current = true;
    },
    question: leave && (
      <Dialog label="Leave without saving?" className="modal" onClose={() => setLeave(null)}>
        <h2 className="heading">Leave without saving?</h2>
        <p>What you typed is not saved, and it is not kept.</p>
        <div className="chips">
          <button type="button" className="btn btn-primary" data-autofocus onClick={() => setLeave(null)}>
            Keep editing
          </button>
          <button
            type="button"
            className="btn btn-danger"
            onClick={() => {
              setLeave(null);
              off.current = true;
              leave.go();
            }}
          >
            Discard
          </button>
        </div>
      </Dialog>
    ),
  };
}
