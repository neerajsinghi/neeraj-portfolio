// Runs the reply script in a real browser against a stand-in for DEV: a local
// server with the parts of the site the script touches (the signed-in marker,
// the comment, the on-demand reply form, POST /comments and the public API).
// Nothing here talks to dev.to.

import assert from "node:assert/strict";
import { mkdtemp, readdir, writeFile } from "node:fs/promises";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test, { after, before } from "node:test";
import { chromium } from "playwright";
import { run } from "./reply.mjs";

// CI uses the Chromium that `playwright install` fetched. Set
// REPLY_TEST_BROWSER=chrome to use an installed Google Chrome instead.
const launch = () => chromium.launch({ channel: process.env.REPLY_TEST_BROWSER || undefined });

let browserError = "";
before(async () => {
  try {
    await (await launch()).close();
  } catch (error) {
    browserError = error.message.split("\n")[0];
    // Skipping quietly in CI would report a pass for tests that never ran.
    if (process.env.CI) throw error;
  }
});

const servers = [];
after(() => {
  for (const server of servers) {
    server.closeAllConnections();
    server.close();
  }
});

// The page DEV serves for a comment, reduced to what the script uses. The
// reply form is built on click and submits the way DEV's handler does: a
// fetch to /comments with a JSON body and no AI disclosure in it.
function commentPage(nodeId, signedIn, formBody, liked) {
  return `<!doctype html>
<body data-user-status="${signedIn ? "logged-in" : "logged-out"}">
  <form id="new_comment"><textarea name="comment[body_markdown]"></textarea></form>
  <div id="comments-container"></div>
  <div id="comment-node-${nodeId}">
    <p>A reader's comment</p>
    <button id="button-for-comment-${nodeId}" class="reaction-button${liked ? " reacted" : ""}" type="button" data-comment-id="${nodeId}">Like</button>
    <button class="toggle-reply-form" type="button">Reply</button>
  </div>
  <script>
    // DEV loads the session's reactions, then marks the page ready.
    setTimeout(() => (document.getElementById("comments-container").dataset.commentsInitialized = "true"), 50);
    const onLike = (event) => {
      const data = new FormData();
      data.append("reactable_type", "Comment");
      data.append("reactable_id", event.target.dataset.commentId);
      fetch("/reactions", { method: "POST", body: data }).catch(() => {});
    };
    document.getElementById("button-for-comment-${nodeId}").addEventListener("click", onLike);
    // DEV adds the new reply to the page with its like button already pressed.
    const showReply = (comment) => {
      const id = parseInt(comment.id_code, 26);
      const button = document.createElement("button");
      button.id = "button-for-comment-" + id;
      button.className = "reaction-button reacted";
      button.type = "button";
      button.dataset.commentId = id;
      button.textContent = "Like";
      button.addEventListener("click", onLike);
      document.body.appendChild(button);
    };
    const node = document.getElementById("comment-node-${nodeId}");
    node.querySelector(".toggle-reply-form").addEventListener("click", () => {
      const form = document.createElement("form");
      form.innerHTML =
        '<textarea name="comment[body_markdown]"></textarea><button type="submit">Submit</button>';
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        const text = form.querySelector("textarea").value;
        const json = JSON.stringify({
          comment: { body_markdown: text, commentable_id: "42", commentable_type: "Article", parent_id: "${nodeId}" },
        });
        fetch("/comments", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: ${formBody === "json" ? "json" : '"comment[body_markdown]=" + encodeURIComponent(text)'},
        })
          .then((response) => (response.status === 200 ? response.json().then(showReply) : null))
          .catch(() => {});
      });
      node.appendChild(form);
    });
  </script>
</body>`;
}

// Starts a stand-in for DEV. `site` describes how it behaves:
//   threads   id_code -> the direct replies the public API shows under it
//   submit    (body) => { status, body } for POST /comments, or "hang"
//   published id_code -> the comment the public API shows for it (else 404)
//   formBody  "json" (DEV today) or "form" (as if the site changed)
//   liked     id_codes the author already likes: "shown" if the page marks
//             them so, "hidden" if it does not
//   likeStatus  the status POST /reactions answers with (default 200)
//   noFirstLike DEV does not like the new reply for its author
async function fakeDEV(site = {}) {
  // likes: every press of a like button, as the comment's number and what
  // DEV did with it. Like DEV, a press on a liked comment takes the like away.
  const seen = { submits: [], pages: [], apiKeys: [], likes: [] };
  const liked = new Set(Object.keys(site.liked ?? {}).map((id) => String(parseInt(id, 26))));
  const server = http.createServer((request, response) => {
    const url = new URL(request.url, "http://localhost");
    const send = (status, body, type = "application/json") => {
      response.writeHead(status, { "content-type": type });
      response.end(typeof body === "string" ? body : JSON.stringify(body));
    };
    if (url.pathname === "/api/users/me") {
      seen.apiKeys.push(request.headers["api-key"]);
      return send(200, { username: "Author" });
    }
    const apiComment = url.pathname.match(/^\/api\/comments\/(\w+)$/);
    if (apiComment) {
      const id = apiComment[1];
      if (site.published?.[id]) return send(200, site.published[id]);
      if (site.threads && id in site.threads) return send(200, { id_code: id, children: site.threads[id] });
      return send(404, { error: "not found" });
    }
    const page = url.pathname.match(/^\/\w+\/comment\/(\w+)$/);
    if (page && request.method === "GET") {
      seen.pages.push(page[1]);
      const signedIn = (request.headers.cookie ?? "").includes("remember_user_token=valid");
      // DEV numbers the comment's node; its URL carries the same id in base 26.
      const shown = site.liked?.[page[1]] === "shown";
      return send(200, commentPage(parseInt(page[1], 26), signedIn, site.formBody ?? "json", shown), "text/html");
    }
    if (url.pathname === "/reactions" && request.method === "POST") {
      let raw = "";
      request.on("data", (chunk) => (raw += chunk));
      request.on("end", () => {
        if (site.likeStatus) return send(site.likeStatus, { error: "no" });
        const id = raw.match(/name="reactable_id"\r\n\r\n(\d+)/)?.[1];
        const result = liked.has(id) ? "destroy" : "create";
        if (result === "create") liked.add(id);
        else liked.delete(id);
        seen.likes.push({ id, result });
        return send(200, { result, category: "like" });
      });
      return undefined;
    }
    if (url.pathname === "/comments" && request.method === "POST") {
      let raw = "";
      request.on("data", (chunk) => (raw += chunk));
      request.on("end", () => {
        seen.submits.push(raw);
        const answer = site.submit ? site.submit(raw) : { status: 200, body: { status: "created", id_code: "new1" } };
        if (answer === "hang") return;
        // DEV likes a new comment for its author before it answers.
        if (answer.status === 200 && answer.body?.id_code && !site.noFirstLike) {
          liked.add(String(parseInt(answer.body.id_code, 26)));
        }
        send(answer.status, answer.body);
      });
      return undefined;
    }
    return send(404, "not found", "text/plain");
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  servers.push(server);
  return { url: `http://127.0.0.1:${server.address().port}`, seen };
}

const quick = { page: 2_000, form: 2_000, submit: 2_000, apiPoll: 20, apiAttempts: 3, betweenReplies: 0 };

// Writes a reply file for the given comment ids and runs the script on it.
async function post(dev, ids, { env = {}, replies } = {}) {
  const dir = await mkdtemp(path.join(os.tmpdir(), "devto-reply-test-"));
  const file = path.join(dir, "replies.json");
  const entries =
    replies ??
    ids.map((id) => ({
      platform: "devto",
      post_id: "42",
      post_title: "A post",
      comment_id: id,
      comment_url: `${dev.url}/reader/comment/${id}`,
      comment: "A reader's comment",
      reply: `Reply to ${id}`,
    }));
  await writeFile(file, JSON.stringify({ replies: entries }));
  const lines = [];
  const log = { log: (line) => lines.push(line), error: (line) => lines.push(line) };
  const shots = path.join(dir, "shots");
  const counts = await run({
    file,
    shots,
    site: dev.url,
    launch,
    timing: quick,
    log,
    env: { DEVTO_COOKIES: "remember_user_token=valid; theme=dark", DEVTO_API_KEY: "test-key", ...env },
  });
  return { counts, lines, shots: await readdir(shots).catch(() => []) };
}

function browserTest(name, body) {
  test(name, async (t) => {
    if (browserError) return t.skip(`no browser to run in: ${browserError}`);
    return body(t);
  });
}

// "new1", the stand-in's new reply, as the page numbers it.
const NEW = String(parseInt("new1", 26));

const some_ai = (id) => ({ id_code: id, ai_disclosure_level: "some_ai" });

browserTest("posts the reply, with the AI disclosure added to DEV's own request", async () => {
  const dev = await fakeDEV({ threads: { ba: [] }, published: { new1: some_ai("new1") } });
  const { counts, lines } = await post(dev, ["ba"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 });
  assert.equal(dev.seen.submits.length, 1);
  assert.deepEqual(JSON.parse(dev.seen.submits[0]), {
    comment: {
      body_markdown: "Reply to ba",
      commentable_id: "42",
      commentable_type: "Article",
      // "ba" in base 26: the reply went into the form under the right comment.
      parent_id: "296",
      ai_disclosure_level: "some_ai",
    },
  });
  assert.deepEqual(dev.seen.apiKeys, ["test-key"]);
  assert.match(lines.join("\n"), /posted with AI disclosure some_ai: ba/);
});

browserTest("likes the comment it answered", async () => {
  const dev = await fakeDEV({ threads: { ba: [] }, published: { new1: some_ai("new1") } });
  const { counts, lines } = await post(dev, ["ba"]);

  assert.equal(counts.posted, 1);
  // "ba" in base 26: the reader's comment, not the new reply.
  assert.deepEqual(dev.seen.likes[0], { id: "296", result: "create" });
  assert.match(lines.join("\n"), /^liked: ba/m);
});

browserTest("takes DEV's automatic like off the new reply", async () => {
  const dev = await fakeDEV({ threads: { b: [] }, published: { new1: some_ai("new1") } });
  const { counts, lines } = await post(dev, ["b"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 });
  assert.deepEqual(dev.seen.likes, [
    { id: "11", result: "create" },
    { id: NEW, result: "destroy" },
  ]);
  assert.doesNotMatch(lines.join("\n"), /::warning/);
});

browserTest("does not leave a like on a reply DEV had not liked", async () => {
  const dev = await fakeDEV({ threads: { b: [] }, noFirstLike: true });
  await post(dev, ["b"]);

  // The first press added a like, so the second took it off again.
  assert.deepEqual(dev.seen.likes.slice(1), [
    { id: NEW, result: "create" },
    { id: NEW, result: "destroy" },
  ]);
});

browserTest("leaves a like the author already gave", async () => {
  const dev = await fakeDEV({ threads: { b: [] }, liked: { b: "shown" } });
  const { counts, lines } = await post(dev, ["b"]);

  assert.equal(counts.posted, 1);
  // Pressing the button would have taken the like away.
  assert.deepEqual(dev.seen.likes, [{ id: NEW, result: "destroy" }]);
  assert.match(lines.join("\n"), /^already liked: b/m);
});

browserTest("puts a like back if the press took it away", async () => {
  // The author likes the comment, but the page did not show it.
  const dev = await fakeDEV({ threads: { b: [] }, liked: { b: "hidden" } });
  const { lines } = await post(dev, ["b"]);

  assert.deepEqual(dev.seen.likes.slice(0, 2), [
    { id: "11", result: "destroy" },
    { id: "11", result: "create" },
  ]);
  assert.match(lines.join("\n"), /^liked: b/m);
});

browserTest("counts the reply as posted, and warns, when the like fails", async () => {
  const dev = await fakeDEV({ threads: { b: [] }, published: { new1: some_ai("new1") }, likeStatus: 429 });
  const { counts, lines, shots } = await post(dev, ["b"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /::warning title=DEV comment not liked::.*\/comment\/b.*HTTP 429/);
  assert.match(lines.join("\n"), /::warning title=DEV reply still liked::.*\/comment\/new1.*HTTP 429/);
  assert.deepEqual(shots, []);
});

browserTest("likes nothing when the reply was not posted", async () => {
  const dev = await fakeDEV({ threads: { b: [], c: [] }, submit: () => ({ status: 422, body: { error: "bad" } }) });
  await post(dev, ["b"]);
  await post(dev, ["c"], { env: { DRY_RUN: "true" } });

  assert.deepEqual(dev.seen.likes, []);
});

browserTest("sends the level set in DEVTO_AI_DISCLOSURE", async () => {
  const dev = await fakeDEV({
    threads: { b: [] },
    published: { new1: { id_code: "new1", ai_disclosure_level: "fully_autonomous" } },
  });
  const { counts } = await post(dev, ["b"], { env: { DEVTO_AI_DISCLOSURE: "fully_autonomous" } });

  assert.equal(counts.posted, 1);
  assert.equal(JSON.parse(dev.seen.submits[0]).comment.ai_disclosure_level, "fully_autonomous");
});

browserTest("leaves a comment the author already answered", async () => {
  const dev = await fakeDEV({ threads: { b: [{ id_code: "x", user: { username: "author" } }], c: [] } });
  const { counts } = await post(dev, ["b", "c"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 1, failed: 0, disclosure_unconfirmed: 1 });
  // The answered comment's page was never opened.
  assert.deepEqual(dev.seen.pages, ["c"]);
  assert.equal(JSON.parse(dev.seen.submits[0]).comment.body_markdown, "Reply to c");
});

browserTest("counts a reply as posted when DEV's API has not caught up, and warns", async () => {
  // DEV accepts the reply, but the public API does not show it yet.
  const dev = await fakeDEV({ threads: { b: [] } });
  const { counts, lines, shots } = await post(dev, ["b"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 0, failed: 0, disclosure_unconfirmed: 1 });
  assert.match(lines.join("\n"), /::warning title=DEV reply posted, disclosure not confirmed::.*\/comment\/new1/);
  assert.deepEqual(shots, []);
});

browserTest("treats DEV refusing a duplicate as already answered", async () => {
  // An earlier run posted this reply; the API still shows the thread empty.
  const dev = await fakeDEV({
    threads: { b: [] },
    submit: () => ({ status: 422, body: { error: "comment already exists" } }),
  });
  const { counts, lines } = await post(dev, ["b"]);

  assert.deepEqual(counts, { posted: 0, already_answered: 1, failed: 0, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /already answered \(DEV has this exact reply\): b/);
});

browserTest("fails a reply DEV refuses, keeps a screenshot, and carries on", async () => {
  let submits = 0;
  const dev = await fakeDEV({
    threads: { b: [], c: [] },
    published: { new1: some_ai("new1") },
    submit: () =>
      ++submits === 1
        ? { status: 422, body: { error: "There was an error in your markdown: bad tag" } }
        : { status: 200, body: { status: "created", id_code: "new1" } },
  });
  const { counts, lines, shots } = await post(dev, ["b", "c"]);

  assert.deepEqual(counts, { posted: 1, already_answered: 0, failed: 1, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /failed: b .*HTTP 422.*error in your markdown/);
  assert.deepEqual(shots, ["b.png"]);
});

browserTest("fails a reply whose AI disclosure DEV recorded differently", async () => {
  const dev = await fakeDEV({
    threads: { b: [] },
    published: { new1: { id_code: "new1", ai_disclosure_level: "not_disclosed" } },
  });
  const { counts, lines } = await post(dev, ["b"]);

  assert.equal(counts.failed, 1);
  assert.equal(counts.posted, 0);
  assert.match(lines.join("\n"), /recorded its AI disclosure as "not_disclosed" instead of "some_ai"/);
});

browserTest("blocks the reply when it cannot add the disclosure", async () => {
  // As if DEV changed its form to stop sending JSON.
  const dev = await fakeDEV({ threads: { b: [] }, formBody: "form" });
  const { counts, lines } = await post(dev, ["b"]);

  assert.deepEqual(counts, { posted: 0, already_answered: 0, failed: 1, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /not posted, because the AI disclosure could not be added/);
  // Nothing reached DEV undisclosed.
  assert.deepEqual(dev.seen.submits, []);
});

browserTest("fails, without guessing, when DEV does not answer the submit", async () => {
  const dev = await fakeDEV({ threads: { b: [] }, submit: () => "hang" });
  const { counts, lines } = await post(dev, ["b"]);

  assert.equal(counts.failed, 1);
  assert.match(lines.join("\n"), /DEV did not answer the submit.*check the thread before re-running/);
});

browserTest("stops at the first reply when the session is not signed in", async () => {
  const dev = await fakeDEV({ threads: { b: [], c: [] } });
  const { counts, lines } = await post(dev, ["b", "c"], { env: { DEVTO_COOKIES: "remember_user_token=expired" } });

  assert.deepEqual(counts, { posted: 0, already_answered: 0, failed: 1, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /not signed in/);
  assert.deepEqual(dev.seen.pages, ["b"]);
  assert.deepEqual(dev.seen.submits, []);
});

browserTest("a dry run types the reply and submits nothing", async () => {
  const dev = await fakeDEV({ threads: { b: [] } });
  const { counts, lines } = await post(dev, ["b"], { env: { DRY_RUN: "true" } });

  assert.deepEqual(counts, { posted: 0, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 });
  assert.match(lines.join("\n"), /dry run, not submitted: b/);
  assert.deepEqual(dev.seen.pages, ["b"]);
  assert.deepEqual(dev.seen.submits, []);
});

test("does nothing, and needs no session, when the file has no DEV replies to post", async () => {
  const dev = await fakeDEV();
  const { counts } = await post(dev, [], {
    env: { DEVTO_COOKIES: "", DEVTO_API_KEY: "" },
    replies: [
      { platform: "linkedin", comment_id: "urn:1", comment_url: "x", reply: "LinkedIn reply" },
      { platform: "devto", comment_id: "b", comment_url: `${dev.url}/reader/comment/b`, reply: "  " },
      { platform: "devto", comment_id: "c", reply: "No URL to open" },
    ],
  });

  assert.deepEqual(counts, { posted: 0, already_answered: 0, failed: 0, disclosure_unconfirmed: 0 });
  assert.deepEqual(dev.seen.apiKeys, []);
});

test("refuses to start without its settings or with a page that is not DEV", async () => {
  const dev = await fakeDEV();
  await assert.rejects(post(dev, ["b"], { env: { DEVTO_COOKIES: "" } }), /DEVTO_COOKIES is required/);
  await assert.rejects(post(dev, ["b"], { env: { DEVTO_API_KEY: "" } }), /DEVTO_API_KEY is required/);
  await assert.rejects(post(dev, ["b"], { env: { DEVTO_AI_DISCLOSURE: "maybe" } }), /DEVTO_AI_DISCLOSURE must be one of/);
  await assert.rejects(
    post(dev, [], {
      replies: [{ platform: "devto", comment_id: "b", comment_url: "https://evil.example/reader/comment/b", reply: "Hi" }],
    }),
    /refusing to open https:\/\/evil\.example/,
  );
  // None of these got as far as asking DEV who the author is.
  assert.deepEqual(dev.seen.apiKeys, []);
});
