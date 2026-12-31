import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type ImportKind } from "../api";
import { importPath } from "../imports";

/**
 * Says which import a thing belongs to (ADR-128 §6), and nothing when it belongs
 * to none. It is a hint beside the thing: when it cannot be read, the page is
 * still right without it.
 */
export function FromImport({ kind, id }: { kind: ImportKind; id: string }) {
  const found = useQuery({ queryKey: ["import-of", kind, [id]], queryFn: () => api.importsOf(kind, [id]), retry: false });
  const from = found.data?.get(id);
  if (!from) return null;
  return (
    <p className="small muted">
      From the import <Link to={importPath(from)}>{from.name}</Link>, number {from.latest.number}. You can change it here; the next import sets it back to what the file says.
    </p>
  );
}
