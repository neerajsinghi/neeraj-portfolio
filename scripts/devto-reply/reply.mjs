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
// After a reply is posted, the comment it answers is liked, and the like DEV
// adds to every new comment on its author's behalf is taken off the reply.
// Left alone, the only like in the exchange would be the author's on their
// own reply. A like that cannot be set is a warning, not a failed reply: the
// reply is already posted.
//
// Every reply is posted with DEV's AI disclosure set. The run fails if DEV
// recorded a different level, and warns if the API did not show the new
// comment in time to check.
//
// Usage: node reply.mjs <reply-file> [screenshot-dir]

import { readFile, mkdir } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { chromium } from "playwright";
import { disclosureLevel, isCommentCreation, withDisclosure } from "./disclosure.mjs";
import { submitOutcome } from "./submit.mjs";

const DEV = "https://dev.to";

// How long each wait lasts, in milliseconds. The tests shorten them.
const TIMING = {
  // The page marking itself signed in, and the comment appearing on it.
  page: 30_000,
  // The reply form appearing after Reply is pressed.
  form: 15_000,
  // DEV answering the submit.
  submit: 45_000,
  // Between looks at the public API for a new comment, and how many looks.
  apiPoll: 3_000,
  apiAttempts: 10,
  // Between replies: a reader does not answer ten comments in ten seconds.
  betweenReplies: 20_000,
};

function parseCookies(header, site) {
  const { hostname, protocol } = new URL(site);
  return header
    .split(";")
    .map((pair) => pair.trim())
    .filter((pair) => pair.includes("="))
    .map((pair) => {
      const at = pair.indexOf("=");
      return {
        name: pair.slice(0, at).trim(),
        value: pair.slice(at + 1).trim(),
        domain: hostname,
        path: "/",
        secure: protocol === "https:",
      };
    });
}

// Posts the DEV replies in a reply file and returns the counts.
//
//   file, shots  the reply file and the directory for failure screenshots
//   env          DEVTO_COOKIES, DEVTO_API_KEY, DRY_RUN, DEVTO_AI_DISCLOSURE
//
// The rest exists for the tests, which run this against a stand-in for DEV:
// site (where DEV is), launch (how to start the browser), timing, and log.
export async function run({
  file,
  shots = "devto-reply-output",
  env = process.env,
  site = DEV,
  launch = () => chromium.launch(),
  timing = {},
  log = console,
}) {
  const wait = { ...TIMING, ...timing };
  const dryRun = env.DRY_RUN === "true";
  const counts = { posted: 0, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 };

  if (!file) throw new Error("usage: node reply.mjs <reply-file> [screenshot-dir]");
  const all = JSON.parse(await readFile(file, "utf8")).replies ?? [];
  const replies = all.filter(
    (reply) => reply.platform === "devto" && reply.reply?.trim() && reply.comment_id && reply.comment_url,
  );
  if (replies.length === 0) return counts;

  if (!env.DEVTO_COOKIES) throw new Error("DEVTO_COOKIES is required");
  if (!env.DEVTO_API_KEY) throw new Error("DEVTO_API_KEY is required");
  for (const reply of replies) {
    if (!reply.comment_url.startsWith(`${site}/`)) throw new Error(`refusing to open ${reply.comment_url}`);
  }
  const level = disclosureLevel(env.DEVTO_AI_DISCLOSURE);

  async function api(route, key) {
    const response = await fetch(`${site}/api${route}`, {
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
    for (let attempt = 0; attempt < wait.apiAttempts; attempt++) {
      try {
        return await api(`/comments/${idCode}`);
      } catch {
        await page.waitForTimeout(wait.apiPoll);
      }
    }
    return undefined;
  }

  // The reply form's own request carries no AI disclosure, so add it on the
  // way out. If the request is not the shape expected, it is blocked rather
  // than sent undisclosed.
  async function discloseAI(page) {
    const state = { disclosed: 0, blocked: "" };
    await page.route(`${site}/comments*`, async (route) => {
      const request = route.request();
      if (!isCommentCreation(request.method(), request.url(), site)) {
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

  async function postReply(page, reply) {
    await page.goto(reply.comment_url, { waitUntil: "domcontentloaded" });
    // The page marks itself signed in once it has loaded the session's user.
    try {
      await page.waitForFunction(() => document.body.dataset.userStatus === "logged-in", null, {
        timeout: wait.page,
      });
    } catch {
      throw new Error("not signed in: DEVTO_COOKIES is missing a session cookie or it has expired");
    }

    // DEV shows comment ids in base 26; the page uses the number.
    const node = page.locator(`#comment-node-${parseInt(reply.comment_id, 26)}`);
    await node.waitFor({ state: "visible", timeout: wait.page });

    // The reply form is added to the page on demand, so find it as the
    // textarea that was not there before Reply was pressed.
    await page.evaluate(() => {
      for (const area of document.querySelectorAll("textarea")) area.dataset.seen = "1";
    });
    const toggle = node.locator(".toggle-reply-form").or(node.getByRole("link", { name: /^reply$/i }));
    await toggle.first().click();
    const area = page.locator('textarea[name="comment[body_markdown]"]:not([data-seen])').first();
    await area.waitFor({ state: "visible", timeout: wait.form });
    await area.fill(reply.reply);
    if (dryRun) return "dry run";

    // DEV answers the form's request with the new comment or an error. That
    // answer, not the cached public API, says whether the reply was posted.
    const isSubmit = (request) => isCommentCreation(request.method(), request.url(), site);
    const answered = page
      .waitForResponse((response) => isSubmit(response.request()), { timeout: wait.submit })
      .then(async (response) => ({ status: response.status(), body: await response.text().catch(() => "") }));
    // A request the disclosure route blocked never gets an answer.
    const dropped = page
      .waitForEvent("requestfailed", { predicate: isSubmit, timeout: wait.submit })
      .then(() => null);
    answered.catch(() => {});
    dropped.catch(() => {});

    const form = page.locator("form").filter({ has: area });
    await form.locator('button[type="submit"]').first().click();
    // null: the request was dropped, or DEV did not answer in time.
    return Promise.any([answered, dropped]).catch(() => null);
  }

  // DEV shows comment ids in base 26; the page numbers its like buttons.
  const likeButton = (page, idCode) => page.locator(`#button-for-comment-${parseInt(idCode, 26)}`);

  // Presses a comment's like button until DEV says the like is in the wanted
  // state: "create" for a like added, "destroy" for one taken away. The
  // button is a toggle, so if the first press went the wrong way the second
  // puts it right.
  async function pressLike(page, button, want) {
    const isLike = (request) =>
      request.method() === "POST" && new URL(request.url()).pathname === "/reactions";
    for (let press = 0; press < 2; press++) {
      const answered = page.waitForResponse((response) => isLike(response.request()), { timeout: wait.submit });
      answered.catch(() => {});
      await button.click();
      const response = await answered;
      if (response.status() !== 200) throw new Error(`DEV refused (HTTP ${response.status()})`);
      const { result } = await response.json();
      if (result === want) return;
    }
    throw new Error(`DEV did not answer "${want}" to either press of the like button`);
  }

  // Likes the comment that was just answered, on the page postReply left
  // open. Returns "liked" or "already liked".
  async function likeComment(page, reply) {
    // Pressing the button on a comment the author already likes would take
    // the like away. The page marks those buttons "reacted" once it has
    // loaded the session's reactions.
    await page
      .locator('#comments-container[data-comments-initialized="true"]')
      .waitFor({ state: "attached", timeout: wait.page });
    const button = likeButton(page, reply.comment_id);
    if (await button.evaluate((element) => element.classList.contains("reacted"))) return "already liked";
    await pressLike(page, button, "create");
    return "liked";
  }

  // Takes DEV's automatic like off the reply just posted. DEV adds that like
  // before it answers the submit, and the page then shows the new reply with
  // its own like button.
  async function unlikeOwnReply(page, idCode) {
    const button = likeButton(page, idCode);
    await button.waitFor({ state: "visible", timeout: wait.form });
    await pressLike(page, button, "destroy");
  }

  // The reply is posted either way, so a like that cannot be set only warns.
  async function settleLikes(page, reply, label, idCode) {
    const firstLine = (error) => error.message.split("\n")[0];
    try {
      log.log(`${await likeComment(page, reply)}: ${label}`);
    } catch (error) {
      log.log(
        `::warning title=DEV comment not liked::Replied to ${reply.comment_url}, but could not like the comment: ${firstLine(error)}`,
      );
    }
    // A reply an earlier run posted is not on this page to unlike.
    if (!idCode) return;
    try {
      await unlikeOwnReply(page, idCode);
    } catch (error) {
      log.log(
        `::warning title=DEV reply still liked::${site}/comment/${idCode} is posted, but DEV's automatic like could not be taken off it: ${firstLine(error)}`,
      );
    }
  }

  const { username } = await api("/users/me", env.DEVTO_API_KEY);

  await mkdir(shots, { recursive: true });
  const browser = await launch();
  try {
    // A service worker would send the page's requests itself, past the route
    // that adds the AI disclosure.
    const context = await browser.newContext({ serviceWorkers: "block" });
    await context.addCookies(parseCookies(env.DEVTO_COOKIES, site));
    const page = await context.newPage();
    const disclosure = await discloseAI(page);

    for (const reply of replies) {
      const label = `${reply.comment_id} (${reply.post_title ?? reply.post_id})`;
      try {
        if (await authorReply(reply.comment_id, username)) {
          counts.already_answered++;
          log.log(`already answered: ${label}`);
          continue;
        }
        const outcome = await postReply(page, reply);
        if (outcome === "dry run") {
          log.log(`dry run, not submitted: ${label}`);
          continue;
        }
        if (disclosure.blocked) {
          const reason = disclosure.blocked;
          disclosure.blocked = "";
          throw new Error(`not posted, because the AI disclosure could not be added: ${reason}`);
        }
        if (!outcome) {
          throw new Error(
            "DEV did not answer the submit, so it is not known whether the reply was posted; check the thread before re-running",
          );
        }
        const result = submitOutcome(outcome.status, outcome.body);
        if (result.kind === "duplicate") {
          // DEV refuses the same text twice under one comment, so an earlier
          // run posted this reply and the API had not caught up.
          counts.already_answered++;
          log.log(`already answered (DEV has this exact reply): ${label}`);
          await settleLikes(page, reply, label);
          continue;
        }
        if (result.kind === "failed") throw new Error(result.reason);
        await settleLikes(page, reply, label, result.idCode);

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
          log.log(`posted with AI disclosure ${level}: ${label}`);
        } else {
          counts.disclosure_unconfirmed++;
          log.log(`posted: ${label}`);
          log.log(
            `::warning title=DEV reply posted, disclosure not confirmed::${site}/comment/${result.idCode} is posted, but DEV's API did not show it in time to confirm its AI disclosure (${level}). Check the tag on the comment.`,
          );
        }
        await page.waitForTimeout(wait.betweenReplies);
      } catch (error) {
        counts.failed++;
        log.error(`failed: ${label}: ${error.message}`);
        await page
          .screenshot({ path: path.join(shots, `${reply.comment_id}.png`), fullPage: false })
          .catch(() => {});
        // Every reply would fail the same way without a session.
        if (error.message.startsWith("not signed in")) break;
      }
    }
  } finally {
    await browser.close();
  }
  return counts;
}

// Run as a command, not when imported by the tests.
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [file, shots] = process.argv.slice(2);
  run({ file, shots }).then(
    (counts) => {
      console.log(JSON.stringify(counts));
      if (counts.failed > 0) process.exit(1);
    },
    (error) => {
      console.error(`devto-reply: ${error.message ?? error}`);
      process.exit(1);
    },
  );
}
