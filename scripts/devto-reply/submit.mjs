// What DEV said when the reply form was submitted.
//
// The form posts to /comments and DEV answers straight away: 200 with the new
// comment, or an error. That answer is the proof a reply was posted. DEV's
// public API is cached and can take a while to show a new comment, so it is
// not used to decide whether the submit worked.

// DEV refuses a comment whose text the same user has already posted under the
// same parent ("comment already exists", or the model's "has already been
// taken"). For a reply that means an earlier run posted it.
const DUPLICATE = /already (exists|been taken)/i;

function errorText(body) {
  try {
    const parsed = JSON.parse(body);
    if (typeof parsed?.error === "string" && parsed.error) return parsed.error;
  } catch {
    // Not JSON: fall through to the raw text.
  }
  return (body ?? "").replace(/\s+/g, " ").trim().slice(0, 200);
}

// Returns { kind: "posted", idCode }, { kind: "duplicate" }, or
// { kind: "failed", reason }.
export function submitOutcome(status, body) {
  if (status === 200) {
    let comment;
    try {
      comment = JSON.parse(body);
    } catch {
      comment = null;
    }
    if (comment?.id_code) return { kind: "posted", idCode: String(comment.id_code) };
    return { kind: "failed", reason: "DEV answered the submit without a comment; check the thread before re-running" };
  }
  const reason = errorText(body);
  if (status === 422 && DUPLICATE.test(reason)) return { kind: "duplicate" };
  if (status === 429) return { kind: "failed", reason: "DEV rate limited the reply; re-run later" };
  return { kind: "failed", reason: `DEV refused the reply (HTTP ${status})${reason ? `: ${reason}` : ""}` };
}
