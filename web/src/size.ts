import type { Capacity } from "./api";

const GIB = 1024 ** 3;
export const gib = (bytes: number) => (bytes < 1024 * GIB ? `${(bytes / GIB).toFixed(1)} GiB` : `${(bytes / GIB / 1024).toFixed(1)} TiB`);

/** "48% of 98.2 GiB"; nothing when the size is not known. */
export const used = (c?: Capacity) => (c && c.totalBytes ? `${Math.round((1 - c.availableBytes / c.totalBytes) * 100)}% of ${gib(c.totalBytes)}` : undefined);
