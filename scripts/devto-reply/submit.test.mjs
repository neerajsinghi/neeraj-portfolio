import assert from "node:assert/strict";
import test from "node:test";
import { submitOutcome } from "./submit.mjs";

test("a created comment is posted, with its id", () => {
  const body = JSON.stringify({ status: "created", id_code: "3o71b", user: { username: "me" } });
  assert.deepEqual(submitOutcome(200, body), { kind: "posted", idCode: "3o71b" });
});

test("a 200 without a comment is not counted as posted", () => {
  for (const body of ["", "<html>", "{}", "null"]) {
    assert.equal(submitOutcome(200, body).kind, "failed");
  }
});

test("DEV refusing an identical reply means it was already posted", () => {
  assert.deepEqual(submitOutcome(422, '{"error":"comment already exists"}'), { kind: "duplicate" });
  assert.deepEqual(submitOutcome(422, '{"error":"Body markdown has already been taken"}'), { kind: "duplicate" });
});

test("other refusals fail with DEV's reason", () => {
  const markdown = submitOutcome(422, '{"error":"There was an error in your markdown: bad tag"}');
  assert.equal(markdown.kind, "failed");
  assert.match(markdown.reason, /HTTP 422.*error in your markdown/);

  const suspended = submitOutcome(401, '{"error":"Your privileges have been suspended."}');
  assert.match(suspended.reason, /HTTP 401.*suspended/);

  assert.match(submitOutcome(429, "Retry later").reason, /rate limited/);
  assert.match(submitOutcome(500, "<html>\n  oops\n</html>").reason, /HTTP 500\): <html> oops <\/html>/);
  assert.equal(submitOutcome(503, "").reason, "DEV refused the reply (HTTP 503)");
});
