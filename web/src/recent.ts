// The hosts opened last in this browser: IDs only, newest first. What is shown
// comes from the hosts the API gives this person, so a host they can no longer
// see drops out.
import { useSyncExternalStore } from "react";

const KEY = "machinarchy.recent";
const listeners = new Set<() => void>();

// Storage can be unavailable (private windows); then nothing is remembered.
function read(): string {
  try {
    return localStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}

function write(value: string) {
  try {
    if (value) localStorage.setItem(KEY, value);
    else localStorage.removeItem(KEY);
  } catch {
    return;
  }
  listeners.forEach((listener) => listener());
}

export function rememberHost(id: string) {
  write([id, ...read().split(",").filter((other) => other && other !== id)].slice(0, 3).join(","));
}

export const forgetHosts = () => write("");

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};

export function useRecentHosts(): string[] {
  return useSyncExternalStore(subscribe, read).split(",").filter(Boolean);
}
