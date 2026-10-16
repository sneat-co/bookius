# Hosting the landing site (`landings/`)

The `landings/` directory is a static **Astro** marketing site, deployed to
**Cloudflare** (Workers static assets) at your product's apex domain. It is the
public, crawlable front door. The signed-in Angular app is **mounted at the root
of the same origin** (not a subdomain — so the landing can read the Firebase auth
session and show the signed-in user), and Cloudflare static assets (no Worker
script) route each request to either the landing or the app. See
[Routing model](#routing-model).

This follows the Sneat **site-hosting-pattern** — the canonical spec lives in
[`backstage/spec/features/site-hosting-pattern`](https://github.com/sneat-co/backstage/blob/main/spec/features/site-hosting-pattern/README.md).
Reference implementations built from this exact scaffold:
[`surpriseless`](https://github.com/sneat-co/surpriseless/tree/main/landings) and
[`requoter`](https://github.com/sneat-co/requoter/tree/main/landings).

---

## Local development

```sh
cd landings
pnpm install
pnpm dev                # Astro dev server (landing pages only)
pnpm run build:landing  # just the Astro landing  -> landings/dist
pnpm build              # combined build: landing + Angular app -> landings/dist
npx wrangler dev        # preview the REAL routing (landing + app) locally
```

`pnpm build` also builds the Angular app (`nx build <id>-app --base-href=/`) and
merges it into `landings/dist` via `scripts/assemble-app.mjs`, so it needs the
repo-root workspace deps installed (`pnpm install` at the repo root), not just
`landings/`. Preview with `wrangler dev` rather than `astro preview` — only
it reproduces the landing/app split (`public/_redirects`) and the SPA-shell fallback.

---

## First-time Cloudflare setup

### 1. Prerequisite: the domain must be a zone in the Cloudflare account

The apex domain (e.g. `myproduct.com`) has to already exist as an **active
zone** in the Sneat Cloudflare account (domain registered + nameservers pointing
at Cloudflare). If it isn't, add it in the dashboard first.

### 2. Set your domain in three places

The scaffold ships with `example.com` placeholders. Replace them with your apex:

| File | Field |
|------|-------|
| `landings/astro.config.mjs` | `site: "https://myproduct.com"` |
| `landings/wrangler.jsonc` | the `routes[].pattern` custom-domain entry |
| `landings/public/robots.txt` | the `Sitemap:` line |

The worker `name` in `wrangler.jsonc` is `template` and is renamed to your
extension id by `customize.sh`.

### 3. Attach the apex as a Cloudflare Custom Domain

The worker serves the apex via a Cloudflare **Custom Domain** (Cloudflare
manages a proxied DNS record + TLS cert for it). There are two ways to create
it — **the permission matters** (see [Token scopes](#token-scopes--permissions)):

- **Dashboard (simplest):** Workers & Pages → your worker → **Settings → Domains
  & Routes → Add → Custom Domain** → add your apex. Cloudflare creates the DNS
  record + cert.
- **CLI / API:** `wrangler deploy` will attempt to attach the `custom_domain`
  routes from `wrangler.jsonc` — **but only if the deploy token has
  `Zone:DNS:Edit`.** A plain OAuth / `workers`-only token **cannot** create a
  custom domain (it fails at the `.../domains/records` step). Either run the
  one-time attach in the dashboard, or use a DNS-scoped token.

### 4. Deploy

Locally (once the custom domain exists):

```sh
cd landings
pnpm build
npx wrangler deploy --config wrangler.jsonc
```

Or via CI: the **Deploy landings (Cloudflare)** GitHub Action
(`.github/workflows/deploy-landings.yml`, `workflow_dispatch`). It needs two
repository secrets:

- `CLOUDFLARE_API_TOKEN` — Workers Scripts:Edit (+ Zone:DNS:Edit if you want CI
  to (re)attach custom domains)
- `CLOUDFLARE_ACCOUNT_ID`

Once the secrets exist you can switch the trigger to `push` on `landings/**`.

---

## `www` vs apex — **recommendation: apex-only**

**Default to apex-only (`myproduct.com`, no `www`).** `www` is a legacy
convention; a modern product does not need it, and apex-only is the simplest
correct setup. The scaffold is apex-only out of the box (one custom-domain route,
no `www`).

**Do NOT** make `www` work by adding it as a *second custom domain* — that
serves the same content on two hosts (duplicate content). And **do not** handle
`www` in the site config — a **zone Redirect Rule** runs at Cloudflare's edge
*before* the site, costs nothing, and keeps `www` out of your routing code.

(This site is assets-only: it has no Worker script, so the landing/app
[routing split](#routing-model) costs no Worker invocations. `www` is handled by
the Redirect Rule below, not by code.)

### If you do want `www` → use a zone Redirect Rule (301 to apex)

A **Redirect Rule** runs at Cloudflare's edge, before Workers, costs nothing,
and keeps static serving free. Two requirements:

**a) A proxied `www` DNS record must exist.** A Redirect Rule only fires if the
request reaches Cloudflare for that hostname, which needs a **proxied
(orange-cloud)** `www` record. The content is irrelevant — a dummy
`AAAA www 100::` (proxied) is ideal, because the redirect happens at the edge and
no origin is ever contacted. (Add it in the dashboard; creating it needs
`Zone:DNS:Edit`.)

**b) The rule itself.** Dashboard → your zone → **Rules → Redirect Rules →
Create rule**:

- **When incoming requests match:** Hostname `equals` `www.myproduct.com`
- **Then (URL Redirect):**
  - Type = **Dynamic**
  - Expression = `concat("https://myproduct.com", http.request.uri.path)`
  - Status code = **301**
  - **Preserve query string** = **On**

Verify:

```sh
curl -sI https://www.myproduct.com/some/path?x=1 | grep -i location
# -> location: https://myproduct.com/some/path?x=1
```

> Creating Redirect Rules via API needs a token with **Zone → Dynamic Redirect:
> Edit** (the `workers`-only and read-only tokens can't). The dashboard is
> usually the quickest path for a single rule.

Every page also emits `<link rel="canonical">` pointing at the apex (from
`astro.config.mjs`'s `site`), so search engines are told the canonical host
regardless.

---

## Token scopes & permissions

What each action requires — useful when a deploy "partially fails":

| Action | Needs |
|--------|-------|
| Deploy the worker + upload assets | `Workers Scripts:Edit` |
| Attach / create a **Custom Domain** | `Zone:DNS:Edit` (creates the proxied DNS record + cert) |
| Create a `www` placeholder DNS record | `Zone:DNS:Edit` |
| Create a **Redirect Rule** | `Zone → Dynamic Redirect:Edit` |
| Read zones / workers / domains | `Zone:Read`, `Account:Read` |

A plain `wrangler login` OAuth token typically has Workers write + `Zone:Read`
only — enough to **deploy the worker**, but **not** to create custom domains,
DNS records, or redirect rules. Do those one-time, zone-level steps in the
dashboard (or with a purpose-scoped API token).

---

## Routing model

One origin, one assets-only Worker (no script), two builds. Per
[backstage ADR 0001](https://github.com/sneat-co/backstage/blob/main/docs/decisions/0001-root-mounted-app-routing.md)
and
[sneat-libs `routing-and-deployment.md`](https://github.com/sneat-co/sneat-libs/blob/main/docs/extension-standards/routing-and-deployment.md):

- The **Angular app is mounted at the root** (`<base href="/">`). Reserved public
  paths serve the **landing**; everything else is an application route:

  | Landing (reserved) | App (everything else) |
  |---|---|
  | `/`, `/{locale}/*`, `/static/*`, `/.well-known/*`, `/robots.txt`, `/sitemap*.xml`, `/favicon.*`, `/manifest.webmanifest` | `/space/...`, `/my`, `/my/settings`, `/event/:id`, `/u/:handle`, `/login`, … |

- **Locales are real folders** (`/{locale}/*` files in the build), not "any
  two-letter segment": a path with a file is served as that file and every other
  path is the app shell, so `/my` (the personal dashboard) never collides with a
  locale. A missing `/{locale}/…` page therefore answers 200 with the app shell
  rather than 404.
- **Content pages live under `/{locale}/*`** (`landings/src/pages/en/*`); the home
  stays at `/`. Don't create flat `/about`, `/pricing`, `/privacy` — use
  `/en/about`, `/en/pricing`, `/en/privacy`.
- `/my` is an application **section**, never the global app prefix (many app pages
  are shared/public: `/event/:id`, `/u/:handle`). Do **not** mount the app under
  `/pwa/` or `/app/` — `public/_redirects` keeps a `/pwa/*` → `/*` 301 as legacy
  compat only.
- **The service worker stays disabled**; when enabled it must not intercept the
  reserved public paths.

### How it's wired

- `landings/public/_redirects` — `/` is rewritten (200) to the landing home
  `landing.html`; `/landing` 301s back to `/`; legacy `/pwa/*` and (where
  present) unprefixed legal-page 301s. No Worker code runs.
- `landings/wrangler.jsonc` — assets-only: no `main`, no `run_worker_first`, and
  `assets.not_found_handling: "single-page-application"`, so any path without a
  file is answered with the app shell (`index.html`), 200, URL kept.
- `landings/scripts/assemble-app.mjs` — `pnpm build` builds the Astro landing,
  builds the app (`--base-href=/`), and merges the app into `landings/dist`,
  moving the landing home to `landing.html` and placing the app's `index.html`
  as the root SPA shell. Angular's hashed JS/CSS + `assets/` don't collide with Astro's
  `_astro/`.

## Topology recap

- **Landing (this `landings/`)** = Astro static build.
- **App** = the Angular SPA in `apps/<id>-app`, built with `--base-href=/`.
- **One origin, two builds, one distribution**, served by **one** assets-only
  Cloudflare Worker (no script) that splits landing vs app per the
  [Routing model](#routing-model) using `_redirects` and the SPA fallback. See the
  [site-hosting-pattern spec](https://github.com/sneat-co/backstage/blob/main/spec/features/site-hosting-pattern/README.md).

## `bookius.app` (second host on this Worker)

This Worker is assets-only, so it cannot branch on the request host. Two hosts
are served from the same `dist/`: `book-online.app` (the landing at `/`,
`landing.html`) and `bookius.app`, which shows a different page at `/`
(`dist/bookius/index.html`, from `src/pages/bookius/index.astro`) and has its own
`robots.txt` (`dist/bookius/robots.txt`, from `public/bookius/robots.txt`).
Host-dependent mapping is therefore a **zone Rewrite URL rule** (Rules ->
Transform Rules -> Rewrite URL; runs at the edge before the Worker, free, URL in
the browser unchanged) on the `bookius.app` zone:

| When (host `bookius.app` and ...) | Rewrite path to |
|---|---|
| path equals `/` | `/bookius/` |
| path equals `/robots.txt` | `/bookius/robots.txt` |

Create these rules **before** the first deploy of this assets-only config;
without them `bookius.app/` shows the `book-online.app` landing. The `www`
hosts of both domains need a zone Redirect Rule (301 to the apex, path and
query preserved).
