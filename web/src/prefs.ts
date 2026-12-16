import { useCallback, useState } from "react";

// usePreference keeps a per-browser choice. Storage can be unavailable
// (private windows), and the page works without it.
export function usePreference(key: string, fallback: string): [string, (value: string) => void] {
  const [value, setValue] = useState(() => {
    try {
      return localStorage.getItem(`machinarchy.${key}`) ?? fallback;
    } catch {
      return fallback;
    }
  });
  const set = useCallback(
    (next: string) => {
      setValue(next);
      try {
        localStorage.setItem(`machinarchy.${key}`, next);
      } catch {
        // Kept for this page only.
      }
    },
    [key],
  );
  return [value, set];
}
