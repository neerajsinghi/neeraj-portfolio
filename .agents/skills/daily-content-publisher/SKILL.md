---
name: daily-content-publisher
description: Draft, review, adapt, schedule, or publish original technical blogs and social posts for Neeraj Singhi. Use for daily posts, blog ideas, Medium, LinkedIn, DEV, cross-posting, content calendars, or publishing automation.
metadata:
  version: 1.0.0
---

# Daily Content Publisher

## Workflow

1. Start from something that happened. Ask Neeraj for a short note (what broke or surprised, the numbers, what changed) or use the oldest file in `content/notes`. Without a note, pick one narrow question from the editorial pillars that a reader can reproduce, and never invent an anecdote.
2. Check existing drafts before selecting a topic. `generate --recent-dir ../content/drafts` rejects a draft that repeats a topic from the last 90 days.
3. Research claims that may have changed. Prefer official documentation and primary sources.
4. Generate a canonical bundle with `go run ./cmd/content generate --note "..." --recent-dir ../content/drafts` from `backend`, then run `go run ./cmd/content render` to draw its cover card and Mermaid diagrams.
5. Review the JSON bundle against the quality gate below. Edit the bundle directly when corrections are needed.
6. Present the draft and adaptations for approval.
7. Publish only after explicit approval. Use `--approve` for public writes.
8. Record returned URLs. Export the Markdown and social copy for manual-only platforms.

## DEV Cadence

- Two articles a week go to DEV: the ones released on Tuesday and Thursday, cross-posted at about 18:30 IST. Daily posting gets an account buried on DEV; articles from the other days stay on the site.
- DEV gets technical articles only. Career, hiring, leadership, and opinion posts stay on LinkedIn; the publisher refuses them.
- Each article takes one of three shapes: a puzzle (a surprising number, then the mechanism), an incident story (what broke, the evidence, the cause, the change), or a measured comparison (two approaches, runnable code, where each wins).
- The author answers every comment within a few hours and comments on other `go` and `distributedsystems` posts on publishing days. Reach on DEV follows conversation, not volume.

## Editorial Positioning

Neeraj's authority comes from 10+ years building production Go services, microservices, SDKs, distributed systems, security controls, data-intensive backends, and AWS delivery systems. Content should reinforce that positioning.

- Keep at least 70% of each article focused on backend mechanics, architecture, failure modes, and tradeoffs.
- Prefer production-quality Go examples over language-neutral pseudocode.
- Write for senior engineers. Skip basic syntax, generic introductions, career advice, frontend tutorials, and technology listicles.
- Cover new technology only through a concrete backend problem, operational constraint, or migration decision.
- Cover AI when the core subject is backend architecture: RAG, retrieval, tool execution, evaluation, security, reliability, observability, or cost.
- Never imply Neeraj used a specific design at an employer unless that fact exists in the profile corpus.

## Topic Pillars

Rotate across these areas while selecting a different thesis within each pillar:

- Go runtime and internals: scheduler, garbage collector, escape analysis, allocations, memory model, compiler, reflection.
- Go concurrency: cancellation, backpressure, worker coordination, race prevention, goroutine leaks, bounded parallelism.
- Go concepts at scale: interfaces, generics, method sets, errors, package boundaries, API design, testing seams.
- Networking and APIs: `net/http`, connection pools, gRPC, WebSockets, streaming, protocol evolution, graceful shutdown.
- Distributed systems: consistency, idempotency, retries, ordering, leases, sagas, outbox, recovery.
- Data systems: MongoDB modeling and indexes, MySQL transactions, Redis caching, pagination, query planning.
- Performance: profiling, latency budgets, contention, batching, compression, capacity, load shedding.
- Security: JWT/RBAC, PKI/mTLS, rate limiting, entitlements, tamper evidence, encryption, secret boundaries.
- Reliability and observability: OpenTelemetry, Prometheus, SLOs, tracing, degradation, incident diagnosis.
- AWS and delivery: Lambda, API Gateway, ECS/ECR, S3, events, Docker, Kubernetes, Terraform, CI/CD.
- Systems engineering: pure Go versus cgo, binary distribution, daemons, metering, cryptographic integrity.
- Modern backend technology: eBPF, WebAssembly components, event streaming, platform engineering, new Go capabilities.
- AI backend engineering: RAG, semantic retrieval, tool execution, evaluation, model gateways, prompt security, token economics.

## Quality Gate

- The article is 600 to 1,000 words on one idea, and its first two sentences state the concrete situation. No "In this article" openings.
- Personal claims come only from the note the article was built on; an article without a note opens with a reproducible scenario and claims no first-hand experience.
- The title makes one specific claim or asks one question in 40 to 60 characters (never more than 70), with a number when the article has one, and avoids clickbait. It is not shaped like "Topic: A, B, and the C Problem" and does not end in "Problem", "Trap", "Boundary", or "Tradeoff"; consecutive posts do not share a title shape.
- The article body does not repeat the title as a `#` heading; the site and DEV render the title themselves.
- The article has one defensible thesis, concrete examples, and meaningful tradeoffs.
- Claims about Neeraj are supported by repository profile or knowledge-base facts.
- Time-sensitive factual claims have primary sources.
- Code is coherent and does not expose credentials or unsafe defaults.
- The conclusion adds a decision framework or next action instead of repeating the introduction.
- The article ends with one specific question to the reader about the central tradeoff, answerable from production experience. Reply to the comments it draws; unanswered comments waste the question.
- The description is useful in search results.
- Tags: three or four, only from the allow-list in `backend/internal/content/tags.go`. `go` when the article has Go code, then the specific technologies or topics readers follow (`kafka`, `redis`, `kubernetes`, `aws`, `security`, `distributedsystems`, `llm`), and at most one broad tag from `backend`, `architecture`, `performance`, `programming`. Anything else is dropped before publishing. Add a tag to the allow-list only after confirming it has regular posts on DEV.
- The bundle has a rendered cover. DEV falls back to the site's Open Graph card when a post has none.
- At most one diagram per article. It shows something the prose depends on (a flow, architecture, or state machine), is laid out top-to-bottom, and has accurate alt text.
- LinkedIn copy is useful without requiring the click and stays below 2,500 characters.
- Social copy stays below 280 characters.
- The article URL is canonical on syndication targets that support canonical metadata.

## Publishing Rules

- No public network write without current, explicit approval.
- DEV: default to an unpublished draft. `--approve` changes `published` to true.
- DEV AI disclosure: a generated bundle carries `"ai_disclosure": "fully_autonomous"` and is published that way. Change it to `some_ai` only when Neeraj has rewritten the article himself, and never to `no_ai` for generated text.
- LinkedIn: `--approve` is mandatory because API creation publishes immediately.
- Medium: export/import manually; Medium does not issue new API integration tokens.
- Substack: export manually unless an official publishing API becomes available.
- Do not publish identical full articles everywhere without canonical handling.
- Do not send secrets, unpublished client information, prompts, or private résumé details to publishing APIs.

## Required Environment

- Generation: `ANTHROPIC_API_KEY`; optional `ANTHROPIC_MODEL`.
- DEV: `DEVTO_API_KEY`.
- LinkedIn: `LINKEDIN_ACCESS_TOKEN`, `LINKEDIN_AUTHOR_URN`, `LINKEDIN_VERSION` in `YYYYMM` format, and the `w_member_social` or appropriate organization permission.

See [platforms.md](references/platforms.md) before adding another connector.