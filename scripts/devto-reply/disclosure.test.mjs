import assert from "node:assert/strict";
import test from "node:test";
import { DEFAULT_LEVEL, disclosureLevel, isCommentCreation, withDisclosure } from "./disclosure.mjs";

// The body DEV's handleCommentSubmit sends.
const formBody = JSON.stringify({
  comment: { body_markdown: "Thanks", commentable_id: "42", commentable_type: "Article", parent_id: "7" },
});

test("adds the level and keeps the form's fields", () => {
  assert.deepEqual(JSON.parse(withDisclosure(formBody, "some_ai")), {
    comment: {
      body_markdown: "Thanks",
      commentable_id: "42",
      commentable_type: "Article",
      parent_id: "7",
      ai_disclosure_level: "some_ai",
    },
  });
});

test("refuses a body it does not recognise", () => {
  for (const body of [null, "", "comment[body_markdown]=hi", "{}", '{"comment":null}', '{"comment":{"body_markdown":""}}']) {
    assert.throws(() => withDisclosure(body, "some_ai"), /comment request body/);
  }
});

test("level defaults to some_ai and rejects unknown values", () => {
  assert.equal(DEFAULT_LEVEL, "some_ai");
  assert.equal(disclosureLevel(undefined), "some_ai");
  assert.equal(disclosureLevel("  "), "some_ai");
  assert.equal(disclosureLevel("fully_autonomous"), "fully_autonomous");
  assert.throws(() => disclosureLevel("not_disclosed"), /DEVTO_AI_DISCLOSURE/);
  assert.throws(() => disclosureLevel("maybe"), /DEVTO_AI_DISCLOSURE/);
});

test("matches only the comment creation request", () => {
  const site = "https://dev.to";
  assert.equal(isCommentCreation("POST", "https://dev.to/comments", site), true);
  assert.equal(isCommentCreation("POST", "https://dev.to/comments?x=1", site), true);
  assert.equal(isCommentCreation("GET", "https://dev.to/comments", site), false);
  assert.equal(isCommentCreation("POST", "https://dev.to/comments/preview", site), false);
  assert.equal(isCommentCreation("POST", "https://evil.example/comments", site), false);
});
