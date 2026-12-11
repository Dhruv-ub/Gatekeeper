export type HealthResponse = {
  status: string;
  service?: string;
  instance_id?: string;
  timestamp?: string;
  checks?: Record<string, string>;
};

export type GatewayStatus = {
  status: string;
  service: string;
  instance_id: string;
  version: string;
  env: string;
  uptime: string;
  rate_limiting: {
    enabled: boolean;
    algorithm: string;
    default_limit: number;
    default_window: string;
    default_burst: number;
  };
};

export type GatewayMetrics = {
  requestsTotal: number;
  statusCodes: Record<string, number>;
  durationSumSeconds: number;
  durationCount: number;
  redisHealthy: boolean;
  sampledAt: number;
};

export type KeyPolicy = {
  limit: number;
  window: string;
  burst: number;
};

export type KnownKey = {
  id: string;
  name: string;
  policy: KeyPolicy;
  createdAt: string;
  revoked: boolean;
};

type CreatedKey = {
  id: string;
  name: string;
  api_key: string;
  policy: KeyPolicy;
};

const adminBase = (import.meta.env.VITE_ADMIN_API_URL || "/admin").replace(/\/+$/, "");
const gatewayBase = (import.meta.env.VITE_GATEWAY_API_URL || "/gateway").replace(/\/+$/, "");
const knownKeysStorage = "gatekeeper-known-keys";

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, {
    ...init,
    headers: {
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      Authorization: `Bearer ${sessionStorage.getItem("gatekeeper-admin-token") || ""}`,
      ...init?.headers,
    },
  });
  if (!response.ok) {
    const body = await response.json().catch(() => null) as { message?: string; error?: string } | null;
    throw new Error(body?.message || body?.error || `Request failed (${response.status})`);
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export function getAdminHealth() {
  return fetch(`${adminBase}/health`).then(async (response) => {
    if (!response.ok) throw new Error(`Admin health check failed (${response.status})`);
    return response.json() as Promise<HealthResponse>;
  });
}

export function getGatewayHealth() {
  return fetch(`${gatewayBase}/health`).then(async (response) => {
    if (!response.ok) throw new Error(`Gateway health check failed (${response.status})`);
    return response.json() as Promise<HealthResponse>;
  });
}

export function getGatewayStatus() {
  return fetch(`${gatewayBase}/api/v1/status`).then(async (response) => {
    if (!response.ok) throw new Error(`Gateway status unavailable (${response.status})`);
    return response.json() as Promise<GatewayStatus>;
  });
}

export async function getGatewayMetrics(): Promise<GatewayMetrics> {
  const response = await fetch(`${gatewayBase}/metrics`);
  if (!response.ok) throw new Error(`Gateway metrics unavailable (${response.status})`);
  return parseGatewayMetrics(await response.text());
}

function parseGatewayMetrics(text: string): GatewayMetrics {
  let requestsTotal = 0;
  let durationSumSeconds = 0;
  let durationCount = 0;
  let redisHealthy = false;
  const statusCodes: Record<string, number> = {};

  for (const line of text.split("\n")) {
    if (!line || line.startsWith("#")) continue;
    const match = line.match(/^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{([^}]*)\})?\s+([-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?)$/);
    if (!match) continue;
    const value = Number(match[3]);
    if (!Number.isFinite(value)) continue;
    const labels = match[2] || "";
    if (match[1] === "gatekeeper_gateway_requests_total") {
      requestsTotal += value;
      const status = labels.match(/(?:^|,)status_code="([^"]+)"/)?.[1];
      if (status) statusCodes[status] = (statusCodes[status] || 0) + value;
    } else if (match[1] === "gatekeeper_gateway_request_duration_seconds_sum") {
      durationSumSeconds += value;
    } else if (match[1] === "gatekeeper_gateway_request_duration_seconds_count") {
      durationCount += value;
    } else if (match[1] === "gatekeeper_redis_health") {
      redisHealthy = value >= 1;
    }
  }

  return { requestsTotal, statusCodes, durationSumSeconds, durationCount, redisHealthy, sampledAt: Date.now() };
}

export async function createKey(input: { name: string; limit: number; window: string; burst: number }) {
  const created = await request<CreatedKey>(`${adminBase}/api/v1/keys`, {
    method: "POST",
    body: JSON.stringify(input),
  });
  let inventoryWarning: string | undefined;
  try {
    writeKnownKeys([{
      id: created.id,
      name: created.name,
      policy: created.policy,
      createdAt: new Date().toISOString(),
      revoked: false,
    }, ...readKnownKeys()]);
  } catch (error) {
    inventoryWarning = error instanceof Error ? error.message : "The key was created, but its local inventory could not be updated.";
  }
  return { ...created, inventoryWarning };
}

export async function revokeKey(id: string) {
  await request<void>(`${adminBase}/api/v1/keys/${encodeURIComponent(id)}`, { method: "DELETE" });
  try {
    writeKnownKeys(readKnownKeys().map((key) => key.id === id ? { ...key, revoked: true } : key));
    return undefined;
  } catch (error) {
    return error instanceof Error ? error.message : "The key was revoked, but its local inventory could not be updated.";
  }
}

export function readKnownKeys(): KnownKey[] {
  const raw = localStorage.getItem(knownKeysStorage);
  if (!raw) return [];
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    throw new Error("The browser key inventory is unreadable. Clear this site's local storage to continue.");
  }
  if (!Array.isArray(value)) {
    throw new Error("The browser key inventory has an invalid format.");
  }
  const entries: unknown[] = value;
  if (!entries.every(isKnownKey)) {
    throw new Error("The browser key inventory contains invalid records.");
  }
  return entries;
}

function writeKnownKeys(keys: KnownKey[]) {
  localStorage.setItem(knownKeysStorage, JSON.stringify(keys));
}

function isKnownKey(value: unknown): value is KnownKey {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  const policy = record.policy;
  if (typeof policy !== "object" || policy === null) return false;
  const policyRecord = policy as Record<string, unknown>;
  return typeof record.id === "string" &&
    typeof record.name === "string" &&
    typeof record.createdAt === "string" &&
    typeof record.revoked === "boolean" &&
    typeof policyRecord.limit === "number" &&
    typeof policyRecord.window === "string" &&
    typeof policyRecord.burst === "number";
}
