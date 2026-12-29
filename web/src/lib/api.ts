export interface Route {
  Domain: string;
  Path: string;
  Header: string;
  Value: string;
  Strip: boolean;
  Enabled: boolean;
}
export interface Upstream {
  ID: string;
  Code: string;
  URL: string;
  Drain: number;
  Op: number;
}
export interface TrafficRule {
  ID: string;
  Name: string;
  Mode: "exact" | "prefix";
  Path: string;
  Enabled: boolean;
}
export interface Application {
  ID: string;
  Name: string;
  Code: string;
  Enabled: boolean;
  Revision: number;
  Allowed: string[];
  Routes: Route[];
  TrafficRules?: TrafficRule[];
  Upstreams: Upstream[];
  Failures: number;
  Cooldown: number;
  NoRetry: boolean;
}
export interface Counts {
  HTTP: number;
  WS: number;
  SSE: number;
  Cooling: boolean;
}
export interface Status {
  state: "ONLINE" | "DRAINING" | "OFFLINE";
  operationVersion: number;
  drainVersion: number;
  allApplied: boolean;
  statsComplete: boolean;
  counts: Counts | null;
  nodes: Record<string, Counts>;
}
export interface State {
  Version: number;
  Apps: Application[];
  Nodes: { ID: string; Fresh: boolean; Seen: string; Version: number }[];
  Status: Record<string, Status>;
}
export interface Token {
  ID: string;
  Kind: string;
  Name: string;
  Suffix: string;
  All: boolean;
  Apps: string[];
  Created: string;
  Revoked: string;
  Last: string;
}
export async function api<T>(
  path: string,
  method = "GET",
  data?: unknown,
): Promise<T> {
  const res = await fetch("/api/" + path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(data),
  });
  if (res.status === 401) window.dispatchEvent(new Event("gate:login"));
  if (!res.ok) throw new Error((await res.text()).trim() || "服务不可用");
  return res.json();
}

export interface TrafficResult {
  Total: string;
  ParentTotal: string;
  Overflow: string;
  Trend: { Hour: number; Count: string }[];
  Rows: {
    ID: string;
    Name: string;
    Kind: "app" | "rule" | "other" | "path";
    Count: string;
  }[];
  AppCode: string;
  RuleName: string;
  Matched: number;
  WrittenAt: number | null;
  Health: "ok" | "disabled" | "incomplete";
  HasRules: boolean;
}
export function getTraffic(params: URLSearchParams): Promise<TrafficResult> {
  return api<TrafficResult>("traffic?" + params);
}
