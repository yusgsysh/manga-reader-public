# UI/UX Upgrade Report

Date: 2026-12-20
Scope: `frontend/src/**`, `frontend/src/index.css`, project-root `DESIGN.md`

## 1. Summary

This upgrade established a single, executable design system for Manga Reader
and applied it across every route and primary component without changing the
backend, API contract, data model, or existing business logic. No new runtime
dependency was added; the existing stack (React 19, Vite, Tailwind v4, Kumo,
Phosphor icons, TanStack Query) was retained.

Delivered:

- `DESIGN.md` covering philosophy, color/semantic tokens, typography, spacing,
  components, radii/shadows, icons, responsive rules, interaction states,
  accessibility, and do/don't guardrails.
- App-level design tokens and shared primitives in `frontend/src/`.
- Upgraded layouts, navigation, auth flow, listing/search/settings/download
  pages, gallery detail, reader toolbar chrome, states, and dialogs.
- Responsive, keyboard, focus, contrast, and reduced-motion fixes.
- Verification via lint, unit tests, typecheck/build, backend tests/vet, and
  Playwright screenshots at desktop/mobile in light/dark themes.

## 2. Design References

Studied `VoltAgent/awesome-design-md` README/catalog and detailed design
analyses relevant to a media-heavy, self-hosted tool:

- **Pinterest** (`design-md/pinterest/DESIGN.md`) — content-first discovery
  grid, quiet chrome around imagery, tight card metadata rhythm. Applied to
  the gallery grid/card hierarchy and contrast of metadata.
- **Linear** (`design-md/linear.app/DESIGN.md`) — dense precise dark chrome,
  hairline surfaces, restrained accent usage, measured heading tracking.
  Applied to token structure, section hierarchy, and interaction restraint.
- **GitHub** (catalog entry, matched the existing app grid/auth direction) —
  hairline-framed surfaces, light/dark parity, grid backdrops. Retained and
  documented instead of replacing the existing auth canvas.
- **Vercel** (catalog entry, already echoed by the existing `.auth-submit` and
  `.login-backdrop` implementation) — monochrome sign-in canvas and one
  high-contrast primary action.

The result is a project-specific **"Quiet Library"** direction, not a copy of
any reference site.

## 3. Audit Findings Addressed

| Area | Issue found | Change |
| --- | --- | --- |
| Page hierarchy | `PageHeader` hid every page `h1` with `sr-only`; secondary routes were icon-only/hidden on mobile, so pages had no visible identity | `PageHeader` now renders a visible 24/28px title, optional description, and wrapping action row; all listing/search/settings/download/history routes pass meaningful copy |
| Header/navigation | Desktop header had no brand; no skip link; mobile drawer did not restore focus | Added `Logo withText` on `lg+`, skip link to `main#main-content`, drawer close focus restore, `aria-expanded`/`aria-controls`, Escape/backdrop/scroll-lock retained |
| Control sizing | Kumo `Button size="sm"` is 26px and used in 35 places; icon buttons were 32–36px even on touch screens | Removed all 26px button usage; standard controls are 36px; mobile icon buttons grow to 40px; auth controls remain 48px; filter/pagination hit areas enlarged |
| Forms | Login/Setup used placeholder-only fields with `sr-only` labels; native `<select>` in settings/users/reader; cookie key status text used raw palette classes | Visible `.field-label` labels + `.field-hint`; shared `AuthShell` + `PasswordInput`; Kumo `Select` replaces native selects; raw amber/red/blue classes replaced with semantic tokens; field IDs/labels unified |
| Contrast | Gallery posted date used `text-kumo-inactive`; category pills hard-coded white text on bright yellow/green fills (< 3:1 contrast) | Metadata uses `text-kumo-subtle`; `readableInkOn()` selects black/white ink by WCAG luminance for every category fill (≥ 4.5:1 verified in tests); chip tokens darkened |
| Tokens | Radius/shadow/header width values were scattered; no shared focus language for custom controls | Added `--app-radius-*`, `--app-shadow-*`, `--app-font-sans`, `--app-header-height`, `--app-max-width`; global `:focus-visible` outline; shared `.field-label`, `.field-hint`, `.filter-pill` |
| Accent consistency | Kumo `Switch` hard-codes blue; custom reader switches duplicated code; TagRules liked-checkbox hard-coded `accent-blue-500` | Added `ToggleSwitch` primitive using `--app-accent`; used in reader settings and Settings dev/sync toggles; TagRules accent uses token |
| Dialogs | Confirmation dialogs were duplicated across pages/settings with drifting layouts | Added `ConfirmDialog` primitive and migrated recently-read cleanup, download delete/cleanup, sync resync, passkey delete, tag pending-delete |
| States | `GalleryDetailPage` used raw `animate-pulse` blocks; `PopularPage` omitted its header while loading/error; download loading was a bare spinner | Shared `Skeleton` in detail/download pages; `PopularPage` keeps `PageHeader` across loading/error/empty; `EmptyState` gets a bordered icon tile and optional title/status role; `ErrorState` gets `role="alert"` and consistent retry action |
| Layout/responsive | Download job rows could squeeze actions on narrow widths; reader panels could overflow short viewports; sticky offsets hard-coded | Job rows reflow to column on mobile; reader panels get `max-h` scroll containment; search/settings use the header-height token; PageHeader actions wrap below titles |
| Misc UX | Torrent detail toggle labeled "Information" in Chinese UI; settings mobile back button lacked hit area; `BackToTop` and overlay shadows hard-coded | Localized to "详细信息" with `aria-expanded`; enlarged back button/menu rows; shadows use app tokens |

## 4. Design System Implementation

### Tokens and base CSS (`frontend/src/index.css`)

- Color: user-selectable `--app-accent`, accent-soft, accent-contrast, ring,
  chip tokens for light/dark; Kumo brand/focus/link tokens mapped to accent;
  `color-scheme` set per mode.
- Layout/shape: `--app-max-width`, `--app-header-height`, radius scale
  (`sm/md/lg/xl`), elevation scale (`sm/md/lg`), shared font stack.
- Base: global accent `:focus-visible` outline for links/buttons/custom
  controls, selection colour, `.card-surface`, `.field-label`, `.field-hint`,
  `.filter-pill`.
- Motion: existing compositor-only keyframes retained; hover transforms gated
  behind `@media (hover: hover)`; reduced-motion rules cover all animations,
  transitions, reader panels, and segment indicators.

### Shared primitives (`frontend/src/components/ui/`)

- `PageHeader` — visible page title, optional description, wrapping actions.
- `Section` — 15px section heading, subtle description, wrapping action slot.
- `ConfirmDialog` — shared confirmation layout with destructive/loading states.
- `ToggleSwitch` — accent-aware 44×24 switch replacing hard-coded Kumo blue.
- `IconButton` — required label, touch-sized on mobile, explicit focus style.
- `Logo` — optional wordmark lockup used in desktop header, drawer, and auth.
- Existing `Chip`, `PageTransition`, `Skeleton`, `useToast` retained and
  aligned with tokens.

### Auth

- Added `AuthShell` and `PasswordInput`; `LoginPage` and `SetupPage` now share
  the same backdrop/panel/header/wordmark structure.
- Added visible labels, autofocus, 48px inputs, 36px visibility toggle with
  `aria-pressed`, setup password hint, and preserved all validation/MFA/passkey
  logic.

### Pages and components

- **Home / Subscriptions / Popular / Bookshelf / RecentlyRead / NotFound** —
  visible headers + descriptions; Popular keeps header in all states; Bookshelf
  filter gets `role="group"`, `aria-pressed`, larger pills; RecentlyRead uses
  `ConfirmDialog` and `secondary-destructive`.
- **Search** — `role="search"` landmark (distinct label so `getByLabelText`
  stays unambiguous), `enterKeyHint`, sticky offset token, advanced toggle
  `aria-expanded`/`aria-controls`, result count `aria-live`, search button
  default size, chips with larger remove targets, elevated suggestion lists.
- **GalleryDetail** — skeleton uses shared shimmer, cover uses token shadow +
  hairline ring, title wraps, actions use consistent icon sizing/aria-hidden,
  invalid-id error has correct "返回" retry label, torrent dialog localized and
  accessible.
- **GalleryCard / PageThumbnailGrid / CategoryChip** — readable metadata and
  contrast-correct category ink; tag button 32px with dialog semantics; hover
  elevation uses `--app-shadow-md`; decorative icons hidden from AT.
- **DownloadManager** — skeleton loading state, responsive job rows with
  wrapping actions, shared `ConfirmDialog`, `aria-busy`, break-words error text,
  semantic `h3` inside sections.
- **Settings** — header description; Kumo `Select` for cookie site and user
  role; labelled sync fields; semantic warning/danger text; accent swatches at
  40px; tokenized sticky offset; shared `ConfirmDialog` for resync; sidebar
  items have 32–36px rows; tags rule checkboxes follow accent.
- **Reader** — `ToggleSwitch` and Kumo `Select` for preferences; panel max-height
  scroll; page-list window buttons have 32px targets; existing keyboard map and
  comimi patches untouched.

## 5. Responsive & Accessibility Verification

Verification covered viewports `1440×900` and `390×844`, light and dark themes,
plus a mocked unauthenticated `/login` render and open mobile drawer:

- Desktop: brand + primary nav + secondary icon nav visible; settings sidebar
  layout; 5–7 column gallery grid; detail cover + info side by side.
- Mobile: menu/logo/search header, drawer sheet, wrapped page header actions,
  2-column gallery grid, stacked detail cover/info/actions, single-column
  settings list, no horizontal overflow observed.
- Dark theme: Kumo surfaces, hairlines, accent soft states, auth grid and
  panels all switch through `data-mode="dark"`; accent-text contrast computed
  via `accentContrast`.

Accessibility improvements: skip link, visible page headings, programmatic
form labels, icon-only accessible names, focus-visible language, mobile 40px
icon targets, contrast-checked category pills, alert/status roles, live search
count, drawer focus restore, reduced-motion support, semantic landmarks/h1.

## 6. Validation Results

| Check | Command | Result |
| --- | --- | --- |
| Frontend lint | `cd frontend && bun run lint` | Pass (`oxlint`, no findings) |
| Frontend unit tests | `cd frontend && bun run test` | Pass — 37 files, 239 tests |
| Frontend typecheck + build | `cd frontend && bun run build` | Pass (`tsc -b && vite build`) |
| Backend tests | `cd backend && go test ./...` | Pass — 745 tests in 48 packages |
| Backend vet | `cd backend && go vet ./...` | Pass |
| Visual regression probe | Playwright + mock server (temp copy of `dist`) | Desktop/mobile/light/dark screenshots reviewed for home, search, settings, gallery detail, downloads, login, drawer |

Notes:

- `frontend/src/domain/gallery/categories.test.ts` was updated intentionally:
  it now asserts source fills are preserved and that computed pill ink meets
  ≥ 4.5:1 contrast (replacing the old assertion that all pills use white text).
- No backend, API, schema, or dependency files were modified.
- The full Playwright E2E script was not run because `frontend/e2e/mock-server.mjs`
  derives its `dist` path from `import.meta.url` (percent-encoded in this
  Unicode workspace path), so the static server cannot resolve it here; this is
  pre-existing and unrelated to the UI changes. Visual verification used a
  temporary ASCII copy of the built `dist/` instead.

## 7. Remaining Notes

- Kumo's built-in `Switch` hard-codes blue; the app now uses `ToggleSwitch`
  where accent consistency matters. Other Kumo internals inherit the mapped
  `--color-kumo-brand` / `--color-kumo-focus` tokens, but Kumo's own source
  cannot be changed locally.
- User-selected custom accent colors are checked with WCAG luminance for
  text-on-accent contrast; extremely low-contrast custom choices on unusual
  surfaces remain bounded by the user's choice.
- ExHentai category fills intentionally retain the upstream source palette;
  only their ink is contrast-corrected.
- The reader's comimi canvas and patched internal controls are third-party
  surfaces and were left behaviorally untouched; app-owned reader chrome was
  aligned with the system.
- No backend business logic, API payloads, cache semantics, cookie handling,
  or sync behavior changed.
