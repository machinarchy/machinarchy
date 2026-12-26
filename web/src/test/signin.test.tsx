import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, expect, test, vi } from "vitest";
import { SignIn } from "../pages/SignIn";
import { QuietContext } from "../quiet";

afterEach(() => vi.unstubAllGlobals());

function mount({ quiet = false, onSignedIn = () => {} } = {}) {
  render(
    <MemoryRouter>
      <QuietContext.Provider value={[quiet, () => {}]}>
        <SignIn onSignedIn={onSignedIn} />
      </QuietContext.Provider>
    </MemoryRouter>,
  );
}
const rivet = () => screen.queryByRole("img", { name: "Rivet holding the Machinarchy banner" });

test("both halves render", () => {
  mount();
  expect(screen.getByText("MACHINARCHY")).toBeInTheDocument();
  expect(rivet()).toBeInTheDocument();
  expect(screen.getByText("The machines have organized.")).toBeInTheDocument();
  expect(screen.getByText("They still ask first.")).toBeInTheDocument();
  expect(screen.getByText("Born from anarchy. Built for order.")).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Sign in" })).toBeInTheDocument();
  expect(screen.getByText(window.location.host)).toBeInTheDocument();
  expect(screen.getByLabelText("Username or email")).toBeInTheDocument();
  expect(screen.getByText(/No account yet\?/)).toBeInTheDocument();
  expect(screen.getByText("machinarchy login")).toBeInTheDocument();
});

test("Quiet mode hides Rivet and the lines, and keeps the wordmark", () => {
  mount({ quiet: true });
  expect(rivet()).toBeNull();
  expect(screen.queryByText("The machines have organized.")).toBeNull();
  expect(screen.queryByText("They still ask first.")).toBeNull();
  expect(screen.getByText("MACHINARCHY")).toBeInTheDocument();
});

test("a narrow window shows only the form, under the wordmark", () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === "(max-width: 899px)",
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  mount();
  expect(rivet()).toBeNull();
  expect(screen.queryByText("Born from anarchy. Built for order.")).toBeNull();
  const wordmark = screen.getByText("MACHINARCHY");
  const heading = screen.getByRole("heading", { name: "Sign in" });
  expect(wordmark.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test.each([
  [401, "invalid credentials"],
  [500, "database is locked"],
])("a failed sign-in (%i) shows the error and leaves the page as it was", async (status, message) => {
  vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ error: message }), { status }));
  const onSignedIn = vi.fn();
  mount({ onSignedIn });
  await userEvent.type(screen.getByLabelText("Username or email"), "maria");
  await userEvent.type(screen.getByLabelText("Password"), "not-the-password");
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(message);
  expect(rivet()).toBeInTheDocument();
  expect(onSignedIn).not.toHaveBeenCalled();
});
