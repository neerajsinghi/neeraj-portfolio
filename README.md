# neerajsinghi.com

Personal portfolio for **Neeraj Singhi** — a live site with an AI agent that answers questions about his work, grounded in his résumé, GitHub, and experience via **RAG** and a **tool-use loop**.

## Architecture

For the complete as-built architecture, request flows, data model, security boundaries, deployment topology, and failure behavior, see [System Design](docs/system-design.md).

All backend routes are versioned under `/api/v1/...` (see [System Design §7](docs/system-design.md#7-backend-api)). The previous unversioned `/api/...` paths remain available as backward-compatible aliases. A ready-to-import [Postman collection](postman/neeraj-portfolio-api.postman_collection.json) with local/production environments covers every endpoint.

```
neeraj-portfolio/
├── backend/                   Go 1.24 API
│   ├── cmd/server/main.go       HTTP server — /api/chat (SSE), /api/github, /api/health
│   └── internal/
│       ├── agent/               Tool-use loop (provider-agnostic)
│       ├── kb/                  Knowledge base + TF-IDF retrieval (RAG)
│       ├── tools/               Tool registry: profile, projects, live blogs, and services
│       ├── github/              Live GitHub repo fetcher
│       └── llm/                 Provider interface + Anthropic, OpenAI, Grok, Gemini impls
├── frontend/                  Next.js 16 (App Router, TypeScript)
│   ├── app/                     Layout + page
│   ├── components/
│   │   ├── sections/            Hero, About, Stack, Experience, Projects, Contact
│   │   ├── AgentConsole.tsx     SSE chat client
│   │   ├── GithubStrip.tsx      Live repo strip
│   │   └── Topology.tsx         Background animation
│   ├── lib/api.ts               Typed API client
│   └── types/                   Shared types (Repo, ChatItem)
├── admin/                     Separate Next.js editorial console
│   ├── app/                     Cognito callback + noindex metadata
│   ├── components/              Draft editor, preview, publish/archive controls
│   └── lib/                     PKCE auth + typed admin API
├── infrastructure/terraform/  AWS infra (Amplify + Lambda default, optional EKS full mode)
│   └── modules/               lambda_api · amplify · vpc · ecr · eks
├── backend/k8s/               Kubernetes manifests (EKS deploy)
├── .github/workflows/         CI/CD pipelines
└── scripts/                   Bootstrap helpers
```

## How the agent works

1. The browser sends the chat history to `POST /api/chat`.
2. The Go backend runs a **tool-use loop** via the `llm.Provider` interface — swap one line in `cmd/server/main.go` to change the model provider.
3. `search_profile` performs **RAG** over the curated profile corpus, while `list_blogs` and `search_blogs` retrieve currently published MongoDB posts.
4. Each loop step streams back as **Server-Sent Events** (`tool`, `sources`, `text`), so the console shows tool calls and retrieved sources live before the final answer.
5. API keys never leave the server.

### Available tools

| Tool                     | Description                                 |
| ------------------------ | ------------------------------------------- |
| `search_profile`         | TF-IDF RAG over the KB (top-N configurable) |
| `list_projects`          | Projects with URLs and tech stack           |
| `get_links`              | Social / contact links                      |
| `get_github_repos`       | Live repos from GitHub API                  |
| `list_blogs`             | Latest published posts with canonical links |
| `search_blogs`           | Topic search over published blog content    |
| `get_services`           | Grounded engineering service areas          |
| `get_skills`             | Skills by category                          |
| `get_education`          | Education history                           |
| `get_certifications`     | Certifications                              |
| `get_experience_summary` | Work experience timeline                    |

### Supported LLM providers

All share the `llm.Provider` interface — zero changes needed in the agent loop.

| Provider      | Package                  | Default model       |
| ------------- | ------------------------ | ------------------- |
| Anthropic     | `internal/llm/anthropic` | `claude-sonnet-4-6` |
| OpenAI        | `internal/llm/openai`    | `gpt-4o`            |
| xAI Grok      | `internal/llm/grok`      | `grok-3`            |
| Google Gemini | `internal/llm/gemini`    | `gemini-2.0-flash`  |

## Run locally

**Prerequisites:** Go 1.24+, Node 20+, an API key for your chosen LLM provider.

### Backend

```bash
cd backend
cp .env.example .env          # set ANTHROPIC_API_KEY (and/or others)
go run ./cmd/server           # http://localhost:8080
```

### Frontend

```bash
cd frontend
cp .env.local.example .env.local   # NEXT_PUBLIC_API_BASE=http://localhost:8080
npm install
npm run dev                        # http://localhost:3000
```

### Tests

```bash
cd backend && go test ./...
```

The backend tests include the content CLI (`generate`, `publish`, `comments draft`, `comments post`) run end to end with DEV, LinkedIn and the model faked, so they need no keys and send nothing.

```bash
cd scripts/devto-reply && npm ci --ignore-scripts && npx playwright install chromium && npm test
```

The reply script's tests run its whole flow in a real browser against a local stand-in for DEV. To use an installed Google Chrome instead of downloading Chromium, run `REPLY_TEST_BROWSER=chrome npm test`. Without a browser the flow tests are skipped locally and fail in CI.

CI runs both: the backend tests on every backend change, the script tests on every change to `scripts/devto-reply`, and again before any DEV reply is posted.

### Docker Compose

```bash
cp backend/.env.example backend/.env   # add your key(s)
docker compose up --build              # backend only (frontend is on Amplify)

# optional: run frontend container locally too
docker compose --profile local-frontend up --build

# MongoDB + backend + both frontends (Cognito values are required for admin login)
docker compose --profile local-frontend --profile local-admin up --build
```

## Configuration

### Backend env vars

| Variable               | Default             | Purpose                                   |
| ---------------------- | ------------------- | ----------------------------------------- |
| `ANTHROPIC_API_KEY`    | —                   | Required for Anthropic provider           |
| `ANTHROPIC_MODEL`      | `claude-sonnet-4-6` | Model override                            |
| `OPENAI_API_KEY`       | —                   | Required for OpenAI provider              |
| `XAI_API_KEY`          | —                   | Required for Grok provider                |
| `GEMINI_API_KEY`       | —                   | Required for Gemini provider              |
| `GITHUB_USER`          | `neerajsinghi`      | GitHub account for repo strip             |
| `GITHUB_TOKEN`         | —                   | Optional — raises GitHub rate limit       |
| `ALLOWED_ORIGIN`       | `*`                 | CORS origin (set to frontend URL in prod) |
| `PORT`                 | `8080`              | HTTP listen port                          |
| `MONGODB_URI`          | —                   | MongoDB Atlas or local connection string  |
| `MONGODB_DATABASE`     | `neeraj_portfolio`  | Blog database name                        |
| `COGNITO_REGION`       | —                   | Cognito user pool region                  |
| `COGNITO_USER_POOL_ID` | —                   | Admin user pool ID                        |
| `COGNITO_CLIENT_ID`    | —                   | Admin web app client ID                   |

### Frontend env vars

| Variable               | Default                 | Purpose                       |
| ---------------------- | ----------------------- | ----------------------------- |
| `NEXT_PUBLIC_API_BASE` | `http://localhost:8080` | Backend URL the browser calls |

The `admin/` app additionally receives `NEXT_PUBLIC_COGNITO_DOMAIN`, `NEXT_PUBLIC_COGNITO_CLIENT_ID`, and `NEXT_PUBLIC_COGNITO_REDIRECT_URI` from Terraform/Amplify.

## Customise

- **Agent knowledge** → `backend/internal/kb/kb.go`
- **Tools / capabilities** → `backend/internal/tools/tools.go`
- **Site content** → `frontend/lib/profile.ts`
- **Switch LLM provider** → change one line in `backend/cmd/server/main.go`
- **Resume PDF** → replace `frontend/public/Neeraj_Singhi_Resume.pdf`

## Infrastructure & CI/CD

Deployed on AWS using Terraform. No long-lived AWS credentials — GitHub Actions authenticates via **OIDC**.

```
Default  → AWS Lambda + API Gateway backend (serverless)
Optional → EKS (Kubernetes) backend via ECR image (full mode)
Frontend → AWS Amplify       (Next.js SSR)
Secrets  → AWS SSM Parameter Store (SecureString)
```

### Cost modes

- `infrastructure_mode="budget"` (default): provisions Lambda + API Gateway + Amplify. This is the mode to target monthly spend under ~$5 at low traffic.
- `infrastructure_mode="full"`: provisions VPC + EKS + ECR + Amplify (significantly higher monthly baseline).

### Custom domain (Route53)

Set these in `terraform.tfvars`:

- `enable_custom_domains = true`
- `root_domain = "neerajsinghi.com"`
- `frontend_subdomain = ""` (apex domain) or e.g. `"app"`
- `api_subdomain = "api"` (backend becomes `api.neerajsinghi.com`)

When enabled:

- Frontend host is auto-mapped in Amplify.
- API Gateway is mapped to your API custom domain with ACM cert + Route53 alias records.
- Backend CORS `ALLOWED_ORIGIN` is auto-derived from the frontend host.
- Admin is deployed as a separate Amplify app at `admin.neerajsinghi.com`.
- Cognito uses authorization code + PKCE, mandatory MFA (TOTP or a user-verified passkey), managed login on the Essentials tier, token revocation, and groups named `admin` and `editor`.
- Admins can add a passkey from the managed login page after signing in with password + TOTP. A passkey that checks a biometric or device PIN satisfies MFA on its own; TOTP stays enabled as the fallback. That one setting (`FactorConfiguration`) isn't in the AWS provider yet, so `terraform apply` sets the whole MFA config with the AWS CLI (`terraform_data.mfa_config` in `modules/cognito`). The user pool resource ignores its MFA fields after creation: if the provider updated them it would reset `FactorConfiguration`, and Cognito then rejects passkey sign-in while MFA is required. Change MFA or passkey settings in the `mfa_config` command, not on the pool. Set `passkey_satisfies_mfa = false` to turn passkey sign-in off.
- To turn `passkey_satisfies_mfa` back on after it was off, first run the module's `set-user-pool-mfa-config` command by hand with `FactorConfiguration=MULTI_FACTOR_WITH_USER_VERIFICATION`, then `terraform apply`. Otherwise Terraform re-adds passkey sign-in to the pool before its CLI step runs, and Cognito rejects that.

### First-time setup

```bash
# 1. Store API keys in SSM (one-time)
export ANTHROPIC_API_KEY=...
export OPENAI_API_KEY=...
export XAI_API_KEY=...
export GEMINI_API_KEY=...
export ALLOWED_ORIGIN=https://your-amplify-url
export MONGODB_URI='mongodb+srv://...'
./scripts/bootstrap-secrets.sh

# 2. Provision AWS infrastructure
cd infrastructure/terraform
cp terraform.tfvars.example terraform.tfvars   # fill in values
terraform init
cd ../..
./scripts/build-lambda.sh      # only the first apply deploys this zip; CI deploys code after that
cd infrastructure/terraform
terraform apply

# Create the first operator without putting a password in Terraform or source.
POOL_ID=$(terraform output -raw cognito_user_pool_id)
aws cognito-idp admin-create-user --user-pool-id "$POOL_ID" --username you@example.com
aws cognito-idp admin-add-user-to-group --user-pool-id "$POOL_ID" --username you@example.com --group-name admin

# Note: keep infrastructure_mode="budget" for low-cost operation.
# Switch to "full" only when you explicitly want EKS.

# — or — run the GitHub Actions workflow:
# Actions → "Bootstrap — Store secrets in SSM" → Run workflow
```

### GitHub repository configuration

Add these under **Settings → Secrets and variables → Actions**:

| Key                    | Type     | Value                                               |
| ---------------------- | -------- | --------------------------------------------------- |
| `AWS_ROLE_ARN`         | Secret   | ARN from `terraform output github_actions_role_arn` |
| `AMPLIFY_APP_ID`       | Secret   | From `terraform output amplify_app_id`              |
| `ADMIN_AMPLIFY_APP_ID` | Secret   | From `terraform output admin_amplify_app_id`        |
| `MONGODB_URI`          | Secret   | Atlas SRV URI for the Lambda runtime                |
| `ANTHROPIC_API_KEY`    | Secret   | Your Anthropic key                                  |
| `OPENAI_API_KEY`       | Secret   | Your OpenAI key                                     |
| `XAI_API_KEY`          | Secret   | Your xAI key                                        |
| `GEMINI_API_KEY`       | Secret   | Your Gemini key                                     |
| `ALLOWED_ORIGIN`       | Secret   | Your Amplify frontend URL                           |
| `PROFILE_GITHUB_TOKEN` | Secret   | Optional read-only PAT, stored as SSM `github-token` |
| `FRONTEND_DEPLOY_TOKEN` | Secret  | Optional fine-grained PAT (this repo only, Actions: read and write). Lets the backend rerun `frontend.yml` when a post is published from the admin console or the scheduled publisher |
| `AWS_REGION`           | Variable | e.g. `ap-south-1`                                   |

### Environment matrix

SSM Parameter Store (path prefix: `/neeraj-portfolio`):

- `anthropic-api-key`
- `openai-api-key`
- `xai-api-key`
- `gemini-api-key`
- `anthropic-model`
- `openai-model`
- `grok-model`
- `gemini-model`
- `github-user`
- `github-token` (optional)
- `port`
- `allowed-origin` (used when `enable_custom_domains=false`; auto-derived in terraform otherwise)
- `mongodb-uri`
- `mongodb-database`
- `content-import-token`, `scheduled-publish-token`, `frontend-revalidate-token`, `devto-api-key` (written by `backend.yml`)
- `linkedin-access-token`, `linkedin-author-urn`, `linkedin-version` (optional; written by `backend.yml`)

Terraform builds the Lambda's whole environment from these parameters on every apply, so a variable set only on the function (console, CLI) is reset to the SSM value, or removed if the parameter is missing. To keep a value that was set by hand, copy it into SSM first:

```bash
AWS_PROFILE=portfolio ./scripts/import-lambda-env-to-ssm.sh   # LinkedIn vars by default
```

### Lambda code deploys

CI owns the backend code: `backend.yml` builds the zip and runs `aws lambda update-function-code` on every push to `main`. Terraform ignores `filename` and `source_code_hash` after the function exists (`lifecycle.ignore_changes` in `modules/lambda_api`), so `terraform apply` never redeploys a local `lambda.zip` over newer CI code, and you don't need to run `scripts/build-lambda.sh` before a routine plan or apply. You still need a zip at `lambda_zip_path` because the provider reads the file (and it's used when the function is first created). To deploy code by hand, use `update-function-code` or the workflow, not Terraform.

Terraform variables (`terraform.tfvars`):

- `aws_region`, `project`, `environment`
- `infrastructure_mode`, `enable_lambda_backend`
- `github_repo`, `github_org_repo`, `github_access_token`
- `enable_custom_domains`, `root_domain`, `frontend_subdomain`, `frontend_enable_www`, `api_subdomain`
- `admin_subdomain`, `admin_frontend_app_root`
- `lambda_zip_path`, `lambda_memory_size`, `lambda_timeout`
- `amplify_branch`, `amplify_frontend_app_root`, `amplify_enable_auto_build`

### GitHub Actions workflows

| Workflow                | Trigger                        | Jobs                                              |
| ----------------------- | ------------------------------ | ------------------------------------------------- |
| `backend.yml`           | Push to `main` → `backend/**`  | Build+vet → build lambda zip → lambda deploy      |
| `frontend.yml`          | Push to `main` → `frontend/**`, or any blog publish (`content-import.yml`, or the backend via `FRONTEND_DEPLOY_TOKEN`) | Type-check+build → Amplify deploy                 |
| `admin.yml`             | Push to `main` → `admin/**`    | Type-check+build → admin Amplify deploy           |
| `bootstrap-secrets.yml` | Manual (`workflow_dispatch`)   | GitHub secrets → SSM Parameter Store              |
| `content-draft.yml`     | Daily at 04:00 IST or manual   | Generate a blog and a LinkedIn bundle, open draft PRs |
| `content-release.yml`   | Two per-weekday slots plus a Tue/Thu DEV slot, or manual | Merge the oldest open draft of the slot's kind and publish it; cross-post to DEV |
| `content-import.yml`    | Draft merged, or dispatched    | Import a blog to the site / post a LinkedIn bundle |
| `content-publish.yml`   | Dispatched with approval       | Publish an approved bundle to DEV and/or LinkedIn |

In `budget` mode, backend deploy targets Lambda and frontend deploy targets Amplify.

### MongoDB Atlas networking

Use an Atlas M0 free cluster for the blog collections and store its SRV connection string only in SSM/GitHub Secrets. The Lambda intentionally stays outside a VPC, which gives it outbound internet access without a NAT gateway (a NAT gateway alone would exceed the budget). Atlas must therefore allow the Lambda's changing public egress addresses; for this low-risk portfolio dataset, use an Atlas database user limited to the blog database, TLS, a strong generated password, and Atlas network access appropriate to serverless egress. Do not place private or authentication data in blog documents. If fixed IP allowlisting becomes mandatory, use Atlas Data API/HTTPS or accept the cost of a VPC egress design instead of adding an unplanned NAT gateway.

## Daily content publishing

The pipeline runs on its own. A blog goes to the site every day, exactly one post goes to LinkedIn every day, and DEV gets two articles a week:

1. **Content - Daily Draft** (04:00 IST) generates two bundles under `content/drafts/` — a blog (`<date>.json`) and a LinkedIn-only post (`<date>-linkedin.json`) — renders their images into `content/images/`, and opens one draft PR each. A kind that still has an open draft waiting is skipped, so a backlog drains instead of leaving every post days stale.
2. **Content - Timed Release** merges the oldest open draft of the slot's kind and starts publishing. Slots follow the best LinkedIn hours per weekday in the audience's local time (IST): the blog late morning (Mon 12:00, Tue–Thu 10:00, Fri 11:00, Sat 09:00, Sun 06:00) and the LinkedIn-only post late afternoon (Mon/Thu 17:00, Tue/Wed 16:00, Fri 15:00, Sat 18:00, Sun 21:00). The sources and the cron table are at the top of `content-release.yml`.
3. A blog bundle is published on the site first, then cross-posted with the site URL as canonical. A LinkedIn-only bundle is posted to LinkedIn.
4. LinkedIn gets one post a day, because two a day competed with each other: on odd days of the year (IST) the blog's own LinkedIn post goes out in the blog slot; on even days the blog goes to the site only and the LinkedIn-only post goes out in its slot. Manual runs are not restricted.
5. DEV gets the article released that morning on Tuesday and Thursday, at 18:30 IST (13:00 UTC), once it is confirmed live on the site. Two a week is deliberate: DEV buries accounts that post daily and rewards an author who answers comments, which an evening slot allows. Articles released on other days stay on the site; run **Content - Publish Approved** with `platforms=devto` to send one by hand.

To stay in control: label a draft PR `hold` to keep it out of the queue, edit the bundle on its branch before the slot, set the repository variable `CONTENT_AUTO_RELEASE=false` to pause releases, or run **Content - Timed Release** manually with a kind or a PR number. Merging a blog PR by hand still only imports it as an admin draft. The release never merges a PR that touches anything besides one bundle, its images, and the note it was built on.

Articles are written to be read on DEV: 600 to 1,000 words on one idea, built on a first-hand note when one is queued in [`content/notes`](content/notes/README.md). Tags are limited to an allow-list of followed DEV tags (`backend/internal/content/tags.go`), a draft that repeats a topic from the last 90 days is rejected and regenerated, and career or opinion posts are never sent to DEV.

Every bundle gets a cover card drawn by the CLI: 1500x630 for an article (DEV's cover ratio, with the text kept inside the centred 1200x630 area) and 1200x630 for a LinkedIn-only post, and an article may carry up to two Mermaid diagrams that `content render` turns into PNGs with [mermaid-cli](https://github.com/mermaid-js/mermaid-cli). Articles embed the diagrams inline and DEV uses the cover as its main image. Images are served from `raw.githubusercontent.com` on `main`, so they resolve once the draft is merged. A diagram that fails to render is dropped.

LinkedIn posts are shaped for reach: plain text only (Markdown is stripped, since LinkedIn shows it as literal symbols), three hashtags, and a single image, the cover card. A blog's LinkedIn post is a short teaser with no URL in the body; the article link is added as the first comment. Commenting needs the `w_member_social_feed` permission, so if LinkedIn refuses the comment the link is edited into the post body instead. Any such fallback, or a failed image upload, shows as a warning on the publish run.

Drafts avoid repeating themselves: each prompt is given the titles of the 30 most recent bundles of its kind, and LinkedIn-only posts rotate through a pool of 24 specific themes in `content-draft.yml`.

Generate or preview locally from `backend`:

```bash
go run ./cmd/content generate \
  --topic "Idempotency patterns for Go services" \
  --note "Retried webhook charged a customer twice; dedupe key expired after 60s, retry arrived at 75s." \
  --recent-dir ../content/drafts \
  --output ../content/drafts/idempotency-patterns.json

# Draws the cover and diagrams (needs `mmdc`: npm i -g @mermaid-js/mermaid-cli).
go run ./cmd/content render \
  --file ../content/drafts/idempotency-patterns.json \
  --images-dir content/images/idempotency-patterns \
  --base-url https://raw.githubusercontent.com/neerajsinghi/neeraj-portfolio/main

# Creates a private DEV draft; LinkedIn is skipped without --approve.
go run ./cmd/content publish \
  --file ../content/drafts/idempotency-patterns.json \
  --platforms devto
```

Public publishing requires `--approve`. Configure `DEVTO_API_KEY` and, for LinkedIn, `LINKEDIN_ACCESS_TOKEN`, `LINKEDIN_AUTHOR_URN`, and `LINKEDIN_VERSION`. Medium remains a manual import because Medium no longer issues new API integration tokens. See the `daily-content-publisher` skill for the editorial and platform rules.

For GitHub Actions, store `DEVTO_API_KEY` and `LINKEDIN_ACCESS_TOKEN` as repository secrets, and `LINKEDIN_AUTHOR_URN`, `LINKEDIN_VERSION`, and `ANTHROPIC_MODEL` as repository variables. The daily workflow also needs the repository setting **Allow GitHub Actions to create and approve pull requests** enabled. Tokens must never be committed to a draft bundle.

### Comment replies

`Content - Comment Replies` runs every three hours. It finds reader comments with no answer yet on DEV articles from the last 30 days, drafts a reply to each, and opens a `content/replies-*` pull request with the batch (`content/replies/README.md` explains how to edit or decline a reply). A LinkedIn reply is not posted if its thread has newer comments by then, because LinkedIn would show it as an answer to the wrong one; the run shows a warning and the newer comment gets its own draft. Only comments addressed to you are drafted: a reader's reply to another reader is left alone unless it mentions you. Merging that pull request is the approval: `Content - Post Replies` then posts the replies. Closing it without merging declines the batch, and its comments are not drafted again. Set the repository variable `CONTENT_COMMENTS=false` to pause the schedule.

- **DEV** has no API for writing comments, so replies are posted by a headless browser (`scripts/devto-reply`) signed in with the `DEVTO_COOKIES` repository secret: the `Cookie` request header copied from a signed-in dev.to tab. That cookie is a full session for the account, so the browser is installed in a separate step that has no secrets, from a committed lockfile and without running install scripts. When that session expires the posting step fails and says so; replace the secret and re-run the workflow with the same file.
- DEV articles carry the same disclosure, from the bundle's `ai_disclosure` field. A generated bundle is published as `some_ai`, which DEV shows on the article as AI-assisted. To label one article differently, change the field on its draft branch: `fully_autonomous` for one published exactly as the model wrote it, `no_ai` for one you wrote without AI. The publish output warns if DEV did not record the level. Imported drafts keep their level as stored posts. The admin console shows it as **AI use** in the editor and sends it with a post, whether you publish to DEV by hand or on a schedule; a post that states no level, or was stored before the field existed, goes out as `some_ai`. Set **AI use** to **No AI** for a post you wrote yourself.
- DEV replies carry DEV's AI disclosure. Each one is posted as `some_ai` (drafted by a model, approved by you), which DEV shows as a tag on the comment, and the posting step fails if DEV recorded a different level. A reply counts as posted when DEV answers the submit with the new comment, so a slow DEV API no longer fails the run; if the API has not caught up in time to check the disclosure, the run shows a warning instead. Re-running is safe: DEV refuses the same reply twice under one comment, and that is counted as already answered. Set the repository variable `DEVTO_AI_DISCLOSURE` to `no_ai` or `fully_autonomous` to change the level.
- **LinkedIn** comments are not checked by default. Reading them needs the `r_member_social` permission, which LinkedIn grants to few apps and has not granted to this one, so answer LinkedIn comments by hand. If the token gets that permission, set the repository variable `CONTENT_COMMENTS_PLATFORMS` to `devto,linkedin`: the run then also checks LinkedIn posts from the last 14 days and posts approved replies through the API.

Both posting steps check the live thread first, so re-running a batch never answers a comment twice.

