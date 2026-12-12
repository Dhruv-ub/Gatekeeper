import http from "k6/http";
import { fail } from "k6";

function env(name, fallback = "") {
  return __ENV[name] || fallback;
}

export function targetUrls() {
  const raw = env("TARGET_URLS", "http://gateway-1:8080");
  const urls = raw.split(",").map((value) => value.trim().replace(/\/+$/, "")).filter(Boolean);
  if (urls.length === 0) fail("TARGET_URLS must contain at least one URL");
  return urls;
}

export function targetUrl(index = 0) {
  const urls = targetUrls();
  return urls[index % urls.length];
}

export function requestParams(apiKey) {
  return {
    headers: {
      "X-API-Key": apiKey,
    },
    timeout: "10s",
  };
}

export function createTestKey({ namePrefix, limit, window, burst }) {
  const adminUrl = env("ADMIN_URL", "http://admin:8081").replace(/\/+$/, "");
  const adminToken = env("ADMIN_API_TOKEN");
  if (!adminToken) fail("ADMIN_API_TOKEN must be provided to create a k6 test key");

  const response = http.post(
    `${adminUrl}/api/v1/keys`,
    JSON.stringify({
      name: `k6-${namePrefix}-${Date.now()}`,
      limit,
      window,
      burst,
    }),
    {
      headers: {
        Authorization: `Bearer ${adminToken}`,
        "Content-Type": "application/json",
      },
      timeout: "10s",
    },
  );

  if (response.status !== 201) {
    fail(`Admin API key creation failed with HTTP ${response.status}: ${response.body}`);
  }

  let body;
  try {
    body = response.json();
  } catch {
    fail("Admin API returned a non-JSON key-creation response");
  }
  if (!body || typeof body.api_key !== "string" || body.api_key.length === 0) {
    fail("Admin API response did not contain api_key");
  }
  return body.api_key;
}

export function integerEnv(name, fallback) {
  const value = Number(env(name, String(fallback)));
  if (!Number.isInteger(value) || value <= 0) fail(`${name} must be a positive integer`);
  return value;
}
