# Third-party software

This repository contains configuration and our own code, under the [MIT licence](../LICENSE). People who pass on built images must include the licences of what is inside them.

Checked for the versions below. Nothing updates this page by itself, so check it again when a pin changes.

## Services

| Service | Pinned version | Licence | What we use it for | Modified? | Licence text from |
|---|---|---|---|---|---|
| [Pi Roam](https://github.com/earendil-works/pi), with the Pi agent | 1.12.0 (npm) | [MIT](pi-roam/LICENSE) | Workspace and agents in each instance | No. Our own plugin is loaded into it | `LICENSE` at tag `v1.12.0`; the npm package has none |
| [Maui](https://github.com/tanishqkancharla/pi-roam-maui), with the font Commit Mono | commit `c35fba7` (source archive, by checksum) | [MIT](maui/LICENSE); the font [OFL 1.1](maui/OFL.txt) | Optional look in each instance, off until switched on | No. Tests, screenshots and tools are left out | `LICENSE-Maui` and `OFL.txt` at that commit; the image keeps both |
| [Caddy](https://github.com/caddyserver/caddy) | 2.11.9 (`caddy:2` image, by digest) | [Apache-2.0](caddy/LICENSE), no NOTICE file | HTTPS in front of edge | No. Our own configuration | `LICENSE` at tag `v2.11.9`; the image has none |
| [Bifrost](https://github.com/maximhq/bifrost) | 2.10.0 (image, by digest) | [Apache-2.0](bifrost/LICENSE), with [notices](bifrost/THIRD_PARTY_NOTICES.md) | Optional AI gateway | No. Our own configuration | `/licenses/` in the image |

The Bifrost image also has `/licenses/THIRD_PARTY_LICENSES.txt`, the full list for what is inside it (about 2 MB, not copied here). Its notices name two Go modules with MPL-2.0 files (`filepath-securejoin`, `go-version`): whoever passes on the image must say where their source is, as the notices do.

Commit Mono, in Maui's `fonts.ts`, is under `OFL.txt` with these copyright lines, which the image has in `OFL-COPYRIGHT.txt`:

> Copyright (c) 2023 Eigil Nikolajsen (eigi0088@gmail.com)  
> Copyright 2023 Commit Mono authors (https://github.com/eigilnikolajsen/commit-mono)

"Caddy" is a registered trademark of Stack Holdings GmbH. The licences above give no right to use a project's name or logo for your own product.

## The admin pages in the browser

| What | Version | Licence | Modified? |
|---|---|---|---|
| [shadcn/ui](https://github.com/shadcn-ui/ui), the components for Base UI (`base-nova`), copied into `web/admin/src/components/ui` | registry of 2026-12-31 | [MIT](shadcn/LICENSE) | Yes: only the parts we use, our colours and sizes, no animation package. `meter.tsx` is its progress bar as a meter |

These npm packages end up in the script that `edge` serves, all from [the lock file](../web/admin/package-lock.json):

| Licence | Packages |
|---|---|
| MIT | `react`, `react-dom`, `scheduler`, `use-sync-external-store`, `@base-ui/react`, `@base-ui/utils`, `@floating-ui/*`, `reselect`, `@babel/runtime`, `clsx`, `tailwind-merge` |
| ISC | `lucide-react` (icons; some come from Feather, MIT) |
| Apache-2.0 | `class-variance-authority` |

The style sheet is made by Tailwind CSS (MIT) and holds its base styles. The other packages in the lock file only build or test. `lightningcss` (MPL-2.0) is among them, and nothing of it is in the result.

## Data

| File | From | Licence | What we changed |
|---|---|---|---|
| [`deploy/gateway/prices.json`](../deploy/gateway/prices.json), prices of AI models | [LiteLLM](https://github.com/BerriAI/litellm), `model_prices_and_context_window.json` at commit `d6d629101a9d739ca75de4135f997ea46afc57d4` of 2026-12-31 | [MIT](litellm/LICENSE) | Only Anthropic, OpenAI and Gemini, only prices, token limits and kind of model, and the provider's field renamed. Announced prices (`scheduled_pricing`) already count. Anthropic's fast mode and US prices are in the fields Bifrost reads. By hand: `gemini-flash-latest` has the prices of Gemini 3.8 Flash, and Claude Opus 5.6 has its fast mode prices |

We found no licence stated for Bifrost's own list at `getbifrost.ai/datasheet`, so we don't ship it. **Renew ours with every release and whenever Bifrost's pin changes:** take the newest commit of [that file](https://github.com/BerriAI/litellm/commits/main/model_prices_and_context_window.json), run `node deploy/gateway/update-prices.mjs <commit>`, look at the diff, and write the commit and date in here.

## Base images

| Image | Used for | Licences |
|---|---|---|
| Alpine 3 | Our control image; also under Caddy | Mixed: among others BusyBox and apk-tools (GPL-2.0), the CA certificates (MPL-2.0 and MIT), musl (MIT). The Caddy image also has curl (curl licence), libidn2 and libunistring (GPL or LGPL) |
| Debian bookworm (`node:26-bookworm-slim`) | Instance image | Mixed, per package in `/usr/share/doc/*/copyright`, much of it GPL and LGPL. We add, among others, git (GPL-2.0), the GNU compiler and make (GPL), Python (PSF), OpenSSH (BSD), GitHub CLI and ripgrep (MIT) |
| Node.js 26 | Instance image; building the admin pages | MIT, with bundled parts listed in `/usr/local/LICENSE` |
| Go 1.27 | Building; the toolchain is also copied into the instance image | BSD-3-Clause (`/usr/local/go/LICENSE` and `PATENTS`) |

GPL and LGPL ask whoever passes on an image to provide, or offer, the source of those programs. MPL-2.0 asks to say where the source of its files is. These are separate programs next to ours, so they don't change the licence of our code.

## Go modules in our binary

From `go.mod`, direct and indirect. The two `seccomp` and `runtime-spec` modules come with the disk limit.

| Licence | Modules |
|---|---|
| Apache-2.0 | `containerd/errdefs`, `containerd/errdefs/pkg`, `coreos/go-oidc` (has a NOTICE file), `distribution/reference`, `docker/go-connections`, `docker/go-units`, `go-jose/go-jose`, `go-logr/logr`, `go-logr/stdr`, `moby/docker-image-spec`, `moby/moby/api`, `moby/moby/client`, `moby/profiles/seccomp`, `opencontainers/go-digest`, `opencontainers/image-spec`, `opencontainers/runtime-spec`, `go.opentelemetry.io/auto/sdk`, `otelhttp`, `otel`, `otel/metric`, `otel/trace` |
| BSD | `golang.org/x/crypto`, `oauth2`, `sys`, `term`, `google/uuid`, `remyoudompheng/bigfft`, `modernc.org/libc`, `mathutil`, `memory`, `sqlite` (SQLite itself is public domain) |
| MIT | `dustin/go-humanize`, `felixge/httpsnoop`; only in non-Linux builds: `Microsoft/go-winio`, `mattn/go-isatty`, `ncruces/go-strftime` |

The Go standard library (BSD-3-Clause) is in the binary too. Our built images don't collect these licence texts yet, so whoever passes one on has to add them.

## Pi Roam's npm packages

From [the lock file](../deploy/instance/pi-roam/package-lock.json). Each installed package keeps its own files under `/opt/pi-roam/node_modules`. All are MIT, ISC, BSD or Apache-2.0, except:

| Package | Licence | What it asks |
|---|---|---|
| `@earendil-works/elanor-fonts` 0.3.0 | SIL Open Font License 1.1 (fonts) | Keep the copyright and licence with the fonts, don't sell them on their own, don't put them under another licence, and give changed fonts another name if the old one is reserved. Texts in the package's `licenses/` |
| `tslib` 2.9.1 | 0BSD | Nothing |

`@earendil-works/pi-roam` states no licence in its npm package; the MIT text above is from its repository. Some packages include other people's code and carry their notices, for example `elanor-react` (Apache-2.0 code from Vercel).
