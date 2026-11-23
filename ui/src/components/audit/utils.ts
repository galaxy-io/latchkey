import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

export const readAuditString = (payload: Record<string, unknown> | undefined, key: string) => {
  const value = payload?.[key];
  return typeof value === "string" ? value : "";
};

const readList = (payload: Record<string, unknown> | undefined, key: string) => {
  const value = payload?.[key];
  return Array.isArray(value) ? value : [];
};

export const readAuditCount = (payload: Record<string, unknown> | undefined, key: string) =>
  readList(payload, key).length;

export const readAuditPayload = (entry: AuditEntry, side?: "before" | "after") =>
  (side ? entry[side] : (entry.after ?? entry.before)) as Record<string, unknown> | undefined;

const sortAuditValue = (value: unknown): unknown => {
  if (Array.isArray(value)) return value.map(sortAuditValue);
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([key, child]) => [key, sortAuditValue(child)]),
    );
  }
  return value;
};

const formatAuditPayloadLines = (payload: AuditEntry["before"]) =>
  payload ? JSON.stringify(sortAuditValue(payload), null, 2).split("\n") : [];

export const createAuditDiff = (before: AuditEntry["before"], after: AuditEntry["after"]) => {
  const removed = formatAuditPayloadLines(before);
  const added = formatAuditPayloadLines(after);
  const lengths = removed.map(() => added.map(() => 0));
  const lengthAt = (i: number, j: number) => lengths[i]?.[j] ?? 0;

  for (let i = removed.length - 1; i >= 0; i--) {
    for (let j = added.length - 1; j >= 0; j--) {
      const row = lengths[i];
      if (!row) continue;
      row[j] =
        removed[i] === added[j]
          ? lengthAt(i + 1, j + 1) + 1
          : Math.max(lengthAt(i + 1, j), lengthAt(i, j + 1));
    }
  }

  const lines: string[] = [];
  let i = 0;
  let j = 0;
  while (i < removed.length && j < added.length) {
    if (removed[i] === added[j]) {
      lines.push(` ${removed[i]}`);
      i++;
      j++;
    } else if (lengthAt(i + 1, j) >= lengthAt(i, j + 1)) {
      lines.push(`-${removed[i]}`);
      i++;
    } else {
      lines.push(`+${added[j]}`);
      j++;
    }
  }
  for (; i < removed.length; i++) lines.push(`-${removed[i]}`);
  for (; j < added.length; j++) lines.push(`+${added[j]}`);
  return lines.join("\n");
};
