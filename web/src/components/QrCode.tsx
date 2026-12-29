import { useMemo } from "react";
import { qr } from "../qr";

/** The picture an authenticator app scans, drawn here. Nothing is sent anywhere. */
export function QrCode({ text, label }: { text: string; label: string }) {
  const grid = useMemo(() => qr(text), [text]);
  if (!grid) return null;
  // Scanners need four empty modules around it, and dark on light in every theme.
  const size = grid.length + 8;
  const path = grid.flatMap((row, y) => row.map((dark, x) => (dark ? `M${x + 4} ${y + 4}h1v1h-1z` : ""))).join("");
  return (
    <svg className="qr" viewBox={`0 0 ${size} ${size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={size} height={size} fill="white" />
      <path d={path} fill="black" />
    </svg>
  );
}
