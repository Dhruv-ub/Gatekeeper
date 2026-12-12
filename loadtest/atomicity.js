import http from "k6/http";
import { check, fail } from "k6";
import { Counter } from "k6/metrics";
import { createTestKey, requestParams, targetUrl } from "./helpers.js";

const successfulRequests = new Counter("atomicity_successes");
const rateLimitedRequests = new Counter("atomicity_rate_limited");
const unexpectedResponses = new Counter("atomicity_unexpected_responses");

export const options = {
  vus: 1,
  iterations: 1,
  batchPerHost: 100,
  summaryTrendStats: ["avg", "min", "med", "max", "p(90)", "p(95)", "p(99)"],
};

export function setup() {
  return {
    apiKey: createTestKey({
      namePrefix: "atomicity",
      limit: 5,
      // A long window prevents a boundary rollover during the 100-request batch.
      window: "1h",
      burst: 5,
    }),
  };
}

export default function (data) {
  const requests = Array.from({ length: 100 }, (_, index) => ({
    method: "GET",
    url: `${targetUrl(index)}/api/v1/test`,
    params: requestParams(data.apiKey),
  }));
  const responses = http.batch(requests);

  let successes = 0;
  let rateLimited = 0;
  let unexpected = 0;
  for (const response of responses) {
    if (response.status >= 200 && response.status < 300) {
      successes += 1;
    } else if (response.status === 429) {
      rateLimited += 1;
    } else {
      unexpected += 1;
    }
  }

  successfulRequests.add(successes);
  rateLimitedRequests.add(rateLimited);
  unexpectedResponses.add(unexpected);

  const exact = successes === 5 && rateLimited === 95 && unexpected === 0;
  check(responses, {
    "exactly 5 succeeded and 95 were rate limited": () => exact,
  });
  if (!exact) {
    fail(`Atomicity result was ${successes} successes, ${rateLimited} HTTP 429s, and ${unexpected} unexpected responses`);
  }
}
