// DEV records how much AI was involved in a comment (ai_disclosure_level) and
// shows a tag on comments that used it. The site's reply form has no control
// for it: its submit handler sends a fixed JSON body to POST /comments, and
// the server accepts ai_disclosure_level there. So the level is added to that
// request on its way out.

// The levels DEV stores. Replies here are drafted by a model and approved by
// the author, which is "some_ai"; "fully_autonomous" is for posts nobody read.
export const LEVELS = ["no_ai", "some_ai", "fully_autonomous"];
export const DEFAULT_LEVEL = "some_ai";

export function disclosureLevel(value) {
  const level = (value ?? "").trim() || DEFAULT_LEVEL;
  if (!LEVELS.includes(level)) {
    throw new Error(`DEVTO_AI_DISCLOSURE must be one of ${LEVELS.join(", ")}; got "${level}"`);
  }
  return level;
}

// Returns the comment-creation request body with the disclosure level set.
// Throws when the body is not the shape DEV's form sends, so a reply is never
// posted without its disclosure because the site changed.
export function withDisclosure(postData, level) {
  let body;
  try {
    body = JSON.parse(postData ?? "");
  } catch {
    throw new Error("the comment request body is not JSON");
  }
  if (!body || typeof body.comment !== "object" || body.comment === null || !body.comment.body_markdown) {
    throw new Error("the comment request body has no comment to disclose");
  }
  body.comment.ai_disclosure_level = level;
  return JSON.stringify(body);
}

// True for the request DEV's reply form makes.
export function isCommentCreation(method, url, site) {
  if (method !== "POST") return false;
  const { origin, pathname } = new URL(url);
  return origin === site && pathname === "/comments";
}
