import { useSyncExternalStore } from "react";

// Up to 720 px wide, as in styles.css.
const narrow = () => window.matchMedia?.("(max-width: 720px)");

/** True on a screen as narrow as a phone's. What only looks different there is in styles.css. */
export function usePhone(): boolean {
  return useSyncExternalStore(
    (changed) => {
      const media = narrow();
      media?.addEventListener("change", changed);
      return () => media?.removeEventListener("change", changed);
    },
    () => !!narrow()?.matches,
  );
}
