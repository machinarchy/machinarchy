import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "@fontsource/chakra-petch/600.css";
import "@fontsource/figtree/400.css";
import "@fontsource/figtree/500.css";
import "@fontsource/figtree/600.css";
import "@fontsource/martian-mono/400.css";
import "@fontsource/martian-mono/500.css";
import { StrictMode, type ComponentType, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import "../../docs/brand/tokens.css";
import { ApiError } from "./api";
import { App } from "./App";
import { Broken } from "./components/Broken";
import "./styles.css";

/** Starts the web UI. The demo on the website starts the same one (src/demo/app.ts), with addresses that need no server. */
export function start(Router: ComponentType<{ children: ReactNode }>) {
  // A session that ends while the page is open leads back to sign-in.
  const expired = (error: Error) => {
    if (error instanceof ApiError && error.status === 401) void queries.invalidateQueries({ queryKey: ["me"] });
  };
  const queries: QueryClient = new QueryClient({
    // What the browser thinks of the network says nothing about a server on this
    // computer. A read that waits for it would leave old data without a word.
    defaultOptions: { queries: { networkMode: "always" } },
    queryCache: new QueryCache({
      onError: (error, query) => {
        if (query.queryKey[0] !== "me") expired(error);
      },
    }),
    mutationCache: new MutationCache({ onError: expired }),
  });

  // The theme before the frame applies the person's choice.
  if (window.matchMedia("(prefers-color-scheme: light)").matches) document.documentElement.dataset.theme = "light";

  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={queries}>
        <Router>
          <Broken>
            <App />
          </Broken>
        </Router>
      </QueryClientProvider>
    </StrictMode>,
  );
}
