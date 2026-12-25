import type { Capacity } from "./api";

export const gib = (bytes: number) => `${(bytes / 1024 ** 3).toFixed(1)} GiB`;

/** "48% of 98.2 GiB"; nothing when the size is not known. */
export const used = (c?: Capacity) => (c && c.totalBytes ? `${Math.round((1 - c.availableBytes / c.totalBytes) * 100)}% of ${gib(c.totalBytes)}` : undefined);
