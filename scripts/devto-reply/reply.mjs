// Posts the approved DEV replies in a reply file (content/replies/*.json).
//
// DEV's API can read comments but has no endpoint that writes one, so this
// drives the site the way a reader would: open the comment, press Reply, type,
// submit. It signs in with the session cookies in DEVTO_COOKIES and takes
// DEV's answer to the submit as the result: the new comment, or an error.
// DEV's public API is cached and can lag, so it is used only to skip comments
// already answered and to check the AI disclosure afterwards.
//
//   DEVTO_COOKIES  the Cookie header of a signed-in dev.to tab ("a=1; b=2")
//   DEVTO_API_KEY  used only to learn which username is the author
//   DRY_RUN=true   open each comment and type the reply, but do not submit
//   DEVTO_AI_DISCLOSURE  the AI disclosure recorded on each reply: some_ai
//                  (default: drafted by a model, approved by the author),
//                  no_ai, or fully_autonomous
//
// Every reply is posted with DEV's AI disclosure set. The run fails if DEV
// recorded a different level, and warns if the API did not show the new
// comment in time to check.
//
// Usage: node reply.mjs <reply-file> [screenshot-dir]

import { readFile, mkdir } from "node:fs/promises";
import path from "node:path";
import { chromium } from "playwright";
import { disclosureLevel, isCommentCreation, withDisclosure } from "./disclosure.mjs";
import { submitOutcome } from "./submit.mjs";

const SITE = "https://dev.to";
const [file, shots = "devto-reply-output"] = process.argv.slice(2);
const dryRun = process.env.DRY_RUN === "true";

function fail(message) {
  console.error(`devto-reply: ${message}`);
  process.exit(1);
}

async function api(route, key) {
  const response = await fetch(`${SITE}/api${route}`, {
    headers: {
      accept: "application/vnd.forem.api-v1+json",
      "user-agent": "neeraj-portfolio-content/1.0",
      ...(key ? { "api-key": key } : {}),
    },
  });
  if (!response.ok) throw new Error(`GET /api${route}: HTTP ${response.status}`);
  return response.json();
}

// A comment is answered once one of its direct replies is the author's.
// Returns that reply, or undefined.
async function authorReply(idCode, username) {
  const comment = await api(`/comments/${idCode}`);
  return (comment.children ?? []).find(
    (child) => child.user?.username?.toLowerCase() === username.toLowerCase(),
  );
}

// DEV's public API is cached, so a comment posted a moment ago may not be
// there yet. Returns the comment once the API has it, or undefined after
// about half a minute.
async function publishedComment(page, idCode) {
  for (let attempt = 0; attempt < 10; attempt++) {
    try {
      return await api(`/comments/${idCode}`);
    } catch {
      await page.waitForTimeout(3_000);
    }
  }
  return undefined;
}

// The reply form's own request carries no AI disclosure, so add it on the way
// out. If the request is not the shape expected, it is blocked rather than
// sent undisclosed.
async function discloseAI(page, level) {
  const state = { disclosed: 0, blocked: "" };
  await page.route(`${SITE}/comments*`, async (route) => {
    const request = route.request();
    if (!isCommentCreation(request.method(), request.url(), SITE)) {
      await route.continue();
      return;
    }
    try {
      const postData = withDisclosure(request.postData(), level);
      state.disclosed++;
      await route.continue({ postData });
    } catch (error) {
      state.blocked = error.message;
      await route.abort();
    }
  });
  return state;
}

function parseCookies(header) {
  return header
    .split(";")
    .map((pair) => pair.trim())
    .filter((pair) => pair.includes("="))
    .map((pair) => {
      const at = pair.indexOf("=");
      return {
        name: pair.slice(0, at).trim(),
        value: pair.slice(at + 1).trim(),
        domain: "dev.to",
        path: "/",
        secure: true,
      };
    });
}

async function postReply(page, reply) {
  await page.goto(reply.comment_url, { waitUntil: "domcontentloaded" });
  // The page marks itself signed in once it has loaded the session's user.
  try {
    await page.waitForFunction(() => document.body.dataset.userStatus === "logged-in", null, {
      timeout: 30_000,
    });
  } catch {
    throw new Error("not signed in: DEVTO_COOKIES is missing a session cookie or it has expired");
  }

  // DEV shows comment ids in base 26; the page uses the number.
  const node = page.locator(`#comment-node-${parseInt(reply.comment_id, 26)}`);
  await node.waitFor({ state: "visible", timeout: 30_000 });

  // The reply form is added to the page on demand, so find it as the
  // textarea that was not there before Reply was pressed.
  await page.evaluate(() => {
    for (const area of document.querySelectorAll("textarea")) area.dataset.seen = "1";
  });
  const toggle = node.locator(".toggle-reply-form").or(node.getByRole("link", { name: /^reply$/i }));
  await toggle.first().click();
  const area = page.locator('textarea[name="comment[body_markdown]"]:not([data-seen])').first();
  await area.waitFor({ state: "visible", timeout: 15_000 });
  await area.fill(reply.reply);
  if (dryRun) return "dry run";

  // DEV answers the form's request with the new comment or an error. That
  // answer, not the cached public API, says whether the reply was posted.
  const isSubmit = (request) => isCommentCreation(request.method(), request.url(), SITE);
  const answered = page
    .waitForResponse((response) => isSubmit(response.request()), { timeout: 45_000 })
    .then(async (response) => ({ status: response.status(), body: await response.text().catch(() => "") }));
  // A request the disclosure route blocked never gets an answer.
  const dropped = page.waitForEvent("requestfailed", { predicate: isSubmit, timeout: 45_000 }).then(() => null);
  answered.catch(() => {});
  dropped.catch(() => {});

  const form = page.locator("form").filter({ has: area });
  await form.locator('button[type="submit"]').first().click();
  // null: the request was dropped, or DEV did not answer in time.
  return Promise.any([answered, dropped]).catch(() => null);
}

async function main() {
  if (!file) fail("usage: node reply.mjs <reply-file> [screenshot-dir]");
  const all = JSON.parse(await readFile(file, "utf8")).replies ?? [];
  const replies = all.filter(
    (reply) => reply.platform === "devto" && reply.reply?.trim() && reply.comment_id && reply.comment_url,
  );
  if (replies.length === 0) {
    console.log(JSON.stringify({ posted: 0, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 }));
    return;
  }
  if (!process.env.DEVTO_COOKIES) fail("DEVTO_COOKIES is required");
  if (!process.env.DEVTO_API_KEY) fail("DEVTO_API_KEY is required");
  for (const reply of replies) {
    if (!reply.comment_url.startsWith(`${SITE}/`)) fail(`refusing to open ${reply.comment_url}`);
  }
  const level = disclosureLevel(process.env.DEVTO_AI_DISCLOSURE);
  const { username } = await api("/users/me", process.env.DEVTO_API_KEY);

  await mkdir(shots, { recursive: true });
  const browser = await chromium.launch();
  // A service worker would send the page's requests itself, past the route
  // that adds the AI disclosure.
  const context = await browser.newContext({ serviceWorkers: "block" });
  await context.addCookies(parseCookies(process.env.DEVTO_COOKIES));
  const page = await context.newPage();
  const disclosure = await discloseAI(page, level);

  const counts = { posted: 0, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 };
  for (const reply of replies) {
    const label = `${reply.comment_id} (${reply.post_title ?? reply.post_id})`;
    try {
      if (await authorReply(reply.comment_id, username)) {
        counts.already_answered++;
        console.log(`already answered: ${label}`);
        continue;
      }
      const outcome = await postReply(page, reply);
      if (outcome === "dry run") {
        console.log(`dry run, not submitted: ${label}`);
        continue;
      }
      if (disclosure.blocked) {
        const reason = disclosure.blocked;
        disclosure.blocked = "";
        throw new Error(`not posted, because the AI disclosure could not be added: ${reason}`);
      }
      if (!outcome) {
        throw new Error("DEV did not answer the submit, so it is not known whether the reply was posted; check the thread before re-running");
      }
      const result = submitOutcome(outcome.status, outcome.body);
      if (result.kind === "duplicate") {
        // DEV refuses the same text twice under one comment, so an earlier
        // run posted this reply and the API had not caught up.
        counts.already_answered++;
        console.log(`already answered (DEV has this exact reply): ${label}`);
        continue;
      }
      if (result.kind === "failed") throw new Error(result.reason);

      // Posted. Only the disclosure is left to check, and only the public
      // API shows it.
      const posted = await publishedComment(page, result.idCode);
      if (posted && posted.ai_disclosure_level !== level) {
        throw new Error(
          `posted, but DEV recorded its AI disclosure as "${posted.ai_disclosure_level}" instead of "${level}"; set it on the comment by hand`,
        );
      }
      counts.posted++;
      if (posted) {
        console.log(`posted with AI disclosure ${level}: ${label}`);
      } else {
        counts.disclosure_unconfirmed++;
        console.log(`posted: ${label}`);
        console.log(
          `::warning title=DEV reply posted, disclosure not confirmed::${SITE}/comment/${result.idCode} is posted, but DEV's API did not show it in time to confirm its AI disclosure (${level}). Check the tag on the comment.`,
        );
      }
      // A reader does not answer ten comments in ten seconds.
      await page.waitForTimeout(20_000);
    } catch (error) {
      counts.failed++;
      console.error(`failed: ${label}: ${error.message}`);
      await page
        .screenshot({ path: path.join(shots, `${reply.comment_id}.png`), fullPage: false })
        .catch(() => {});
      // Every reply would fail the same way without a session.
      if (error.message.startsWith("not signed in")) break;
    }
  }
  await browser.close();
  console.log(JSON.stringify(counts));
  if (counts.failed > 0) process.exit(1);
}

main().catch((error) => fail(error.stack ?? String(error)));
