import { useEffect, useRef } from "react";
import { Link, useLocation } from "react-router";
import type { PreviousSignIn } from "../api";
import { visible } from "../visible";
import { Ago } from "./Ago";
import { Icon } from "./Icon";

/** After signing in: the time before this one. It goes with the next page, but failed tries stay until closed. */
export function LastSignIn({ previous, onClose }: { previous: PreviousSignIn; onClose: () => void }) {
  const { pathname } = useLocation();
  const first = useRef(pathname);
  const failed = previous.failedTries;
  useEffect(() => {
    // "/" only leads on to the first page.
    if (first.current === "/") first.current = pathname;
    if (pathname !== first.current && !failed) onClose();
  }, [pathname, failed, onClose]);
  return (
    <section className={failed ? "alert last-sign-in" : "card last-sign-in"} aria-label="Your last sign-in">
      <p>
        {failed > 0 && (
          <>
            <strong>{failed === 1 ? "1 try to sign in to your account has" : `${failed} tries to sign in to your account have`} failed since your last sign-in</strong>, with a wrong password or code.{" "}
          </>
        )}
        {failed > 0 ? "That was" : "You last signed in"} <Ago at={previous.at} /> with {visible(previous.client)}
        {previous.clientIp && <>, from {visible(previous.clientIp)}</>}. If that was not you, <Link to="/account">change your password</Link>.
      </p>
      <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
        <Icon name="close" size={16} />
      </button>
    </section>
  );
}
