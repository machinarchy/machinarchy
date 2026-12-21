import { Link } from "react-router";
import { Lamp } from "./Lamp";

// The server refused this read for the signed-in role (403). Plain, with no retry:
// asking again gives the same answer until an owner changes the role.
export function NoPermission({ what, message }: { what: string; message?: string }) {
  return (
    <section className="card failure no-permission" role="alert">
      <p>
        <Lamp state="attention" label="No permission" /> <span className="small muted">403</span>
      </p>
      <h2 className="title">Your role can't open this</h2>
      <p>{what}.{message ? ` The server said: ${message}` : ""}</p>
      <p className="small muted">Nothing is wrong with the server or the hosts. Ask an owner of this workspace to change your role or to do it for you.</p>
      <div className="actions">
        <Link to="/hosts" className="btn">
          Go to Hosts
        </Link>
      </div>
    </section>
  );
}
