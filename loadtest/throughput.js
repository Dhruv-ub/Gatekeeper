import http from "k6/http";
import { check } from "k6";
import { createTestKey, integerEnv, requestParams, targetUrl } from "./helpers.js";

export const options = {
  vus: integerEnv("VUS", 20),
  duration: __ENV.DURATION || "30s",
  summaryTrendStats: ["avg", "min", "med", "max", "p(90)", "p(95)", "p(99)"],
};

export function setup() {
  return {
    apiKey: createTestKey({
      namePrefix: "throughput",
      limit: 1000000,
      window: "1h",
      burst: 1000000,
    }),
  };
}

export default function (data) {
  const response = http.get(`${targetUrl(__VU + __ITER)}/api/v1/test`, requestParams(data.apiKey));
  check(response, {
    "gateway request succeeded": (result) => result.status >= 200 && result.status < 400,
  });
}
