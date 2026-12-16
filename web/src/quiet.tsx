import { createContext, useContext, type ReactNode } from "react";

// Quiet mode hides Rivet and the friendly lines and stops small animations.
export const QuietContext = createContext<[boolean, (quiet: boolean) => void]>([false, () => {}]);

export const useQuiet = () => useContext(QuietContext);

/** A friendly line. Plain facts do not go in here: Quiet mode drops it. */
export function Voice({ children }: { children: ReactNode }) {
  const [quiet] = useQuiet();
  return quiet ? null : <p className="voice">{children}</p>;
}
