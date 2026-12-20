# Manga Reader — Design System

This document is the source of truth for Manga Reader's visual and interaction
language. It describes the system that is actually shipped in
`frontend/src/`: Kumo primitives, Tailwind v4 utilities, and the app tokens in
`frontend/src/index.css`. When this document and the code disagree, fix the
code or fix the prose — do not leave the drift in place.

## Design Philosophy & Visual Identity

**Quiet Library.** Manga Reader is a self-hosted, reading-first library: cover
art is the loudest thing on the page, and every piece of chrome around it
steps back. The identity is near-neutral ink-on-paper, crisp hairlines, a
single user-selectable accent, compact desktop density, and generous room for
the gallery grid and the reader.

The design adapts four references from
[VoltAgent/awesome-design-md](https://github.com/VoltAgent/awesome-design-md):

- **GitHub** — hairline-framed surfaces, light/dark parity, and a faint grid
  backdrop for the auth canvas.
- **Linear** — precise chrome, restrained motion, measured negative tracking on
  headings, and small semantic accents instead of decoration.
- **Pinterest** — imagery-first 3:4 discovery cards, quiet metadata rows, and
  tight grid rhythm.
- **Vercel** — a monochrome, cardless-on-grid sign-in canvas; one high-contrast
  action per moment.

Principles:

1. **Content first, chrome second.** Covers and page thumbnails carry the
   colour. UI surfaces are neutral and separated by 1px hairlines rather than
   heavy shadows.
2. **One accent, user-owned.** The default is a single blue; users may pick
   another preset or custom colour in Settings → Appearance. The accent is
   reserved for active destinations, primary actions, selection, focus, and
   reading progress — never decoration.
3. **Dense, not cramped.** Desktop keeps compact 36px controls and tight card
   metadata; touch layouts grow hit areas and reflow instead of scaling down.
4. **Flat by default.** Gradients, glass, and elevation are limited to
   functional cases: the auth grid backdrop, the reader's floating control
   layer, reading-progress fills, and true overlays (drawer, popover, dialog,
   toast).
5. **States are designed, not afterthoughts.** Loading uses skeletons shaped
   like the destination; empty, error, disabled, busy, and focus states are
   shared primitives.

## Color Palette & Semantic Tokens

Kumo supplies the neutral surface and text ladder (`--color-kumo-*`,
`--text-color-kumo-*`); Manga Reader layers its accent, chip, shape, and
elevation tokens on top in `src/index.css`.

### App tokens

| Token | Light | Dark | Role |
| --- | --- | --- | --- |
| `--app-accent` | `#2563eb` | derived per mode; default resolves to ≈ `#6692f1` (`#60a5fa` CSS fallback) | Active nav, primary action, focus ring, progress |
| `--app-accent-soft` | 12% accent mix | 18% accent mix | Active nav background, soft selected surfaces |
| `--app-accent-contrast` | `#ffffff` or `#0b1220` | computed by WCAG luminance | Text/icons on solid accent fills |
| `--app-ring` | 45% accent mix | 50% accent mix | Focus halo where a ring token is needed |
| `--app-chip-bg` | `#f1f5f9` | `#27272a` | Neutral chips / removable filter chips |
| `--app-chip-fg` | `#475569` | `#e4e4e7` | Chip label ink |
| `--color-kumo-brand` | `#2563eb` | `#3b82f6` (runtime override tracks accent) | Kumo brand consumers |
| `--color-kumo-brand-hover` | `#1d4ed8` | `#60a5fa` (runtime override) | Brand hover |

Dark mode lightens the chosen accent by mixing 30% white so it stays legible
on dark surfaces (`resolveAccent` in `src/lib/accent.ts`). `accentContrast`
picks readable text on top of the resulting fill. Presets and custom colours
go through the same code path.

### Neutral and semantic surfaces (Kumo)

| Intent | Utility | Notes |
| --- | --- | --- |
| Page canvas | `bg-kumo-base` | Pure white in light mode; near-black neutral in dark |
| Card / panel surface | `bg-kumo-elevated` | Used by `.card-surface`, popovers, drawer, empty-state icon tile |
| Recessed well | `bg-kumo-recessed` | Cover placeholders, skeleton base, inset controls, code blocks |
| Hover tint | `bg-kumo-tint` | Hover backgrounds for links, ghost buttons, drawers |
| Hairline border | `border-kumo-hairline` | Default 1px separator and card outline |
| Primary ink | `text-kumo-default` | Body and headings |
| Secondary ink | `text-kumo-subtle` | Descriptions, metadata, inactive nav |
| Placeholder ink | Kumo input placeholder token | Input placeholders only; never labels |
| Danger | `text-kumo-danger`, `bg-kumo-danger/10` | Errors, destructive actions |
| Warning | `text-kumo-warning`, `bg-kumo-warning-tint` | Partial configuration, cautions |
| Success | `text-kumo-success`, `bg-kumo-success/10` | Valid/pass states, offline hint chips |
| Info | `text-kumo-info` | Informational badges |

Rules:

- Do not use `text-kumo-inactive` for meaningful text such as dates or
  metadata; it is reserved for disabled/decorative marks. Posted dates use
  `text-kumo-subtle`.
- No raw Tailwind palette colours for semantic UI (`text-red-500`,
  `text-amber-600`, `accent-blue-500`). Use Kumo semantic tokens or the app
  accent token.
- Category pills keep the ExHentai source fill palette (`domain/gallery/categories.ts`)
  but compute their ink with `readableInkOn()` — white or black, whichever
  yields ≥ 4.5:1 contrast. Do not hard-code `#fff` text on category fills.
- Auth pages use the `.login-backdrop` grid + `.auth-panel` sheet. The grid is
  the only decorative background in the product.

## Typography & Hierarchy

**Family:** `Inter Variable` loaded locally, with system UI and CJK fallbacks
(`PingFang SC`, `Hiragino Sans GB`, `Microsoft YaHei`). The stack is
centralised as `--app-font-sans`. Numeric metadata uses `font-variant-numeric:
tabular-nums` (`body` default plus `.tnum`). Mono snippets (cookies, API keys,
tag namespaces, hex values) use Tailwind's `font-mono`.

| Role | Size / weight / tracking | Implementation |
| --- | --- | --- |
| Page title (`h1`) | 24px → 28px from `sm`, 600, `-0.02em` | `PageHeader` |
| Gallery detail title (`h1`) | 20px → 24px → 30px, 600, tracking-tight | `GalleryDetailPage` |
| Auth title (`h1`) | 28px → 32px, 600, `-0.02em` | `AuthShell` |
| Auth eyebrow wordmark | 11px, 600, uppercase, `0.18em` | `AuthShell`, above the auth title |
| Reader title | 15px, 600, truncates in top bar | `ReaderToolbar` |
| Section title (`h2`) | 15px, 600, tracking-tight | `Section` |
| Card title / job title (`h3`) | 14px, 600, line-height 20px, 2-line clamp in grids | `GalleryCard`, job rows |
| Body / controls | 14px, 400–500 | Kumo defaults, forms, prompts |
| Descriptions / labels | 13px, 500 label; 14px body description | `.field-label`, `PageHeader` description |
| Metadata / helper | 12px, line-height 1.25–1.5 | Dates, counts, hints, chips, badges |
| Code / identifiers | 12–14px monospace | Cookies, keys, tag namespaces, hex input |

Hierarchy is always: one visible `h1` per page (`PageHeader`, detail title,
auth title, or use `PageHeader`'s title), then `Section` headings, then card /
job titles, then metadata. Do not hide page titles with `sr-only`; the sticky
header is navigation, not a substitute for a page heading.

## Spacing & Layout

- **Scale:** 4px base unit. Common steps: 4 / 8 / 12 / 16 / 20 / 24 / 32 / 40
  / 56px. Use Tailwind spacing utilities; avoid arbitrary pixel values except
  for measured shell constants.
- **Container:** `.app-container` fills up to `--app-max-width: 1600px` and
  pads inline `16px` (`<768`), `24px` (`768+`), `32px` (`1024+`), `40px`
  (`1440+`). Main content is padded `20px` top / `40px` bottom on mobile and
  `24px` / `56px` on `md+`.
- **Header:** sticky, `--app-header-height: 3.5rem` (56px) plus safe-area
  top padding. Sticky search and settings sidebars offset from this token, not
  hard-coded pixel values.
- **Reading width:** settings is constrained to `max-w-6xl` (1152px) with a
  240px sidebar and 40px gap at `lg+`. Auth panel is `max-w-[24rem]` (384px).
  Gallery grids intentionally use the full container.
- **Gallery grid (`.gallery-grid`):** 2 columns `<480`, 3 `<768`, 4 `<1024`,
  5 `<1440`, 6 `<1920`, 7 at `1920+`; gaps grow 12 → 16 → 20 → 24px.
- **Page thumbnails (`.page-thumb-grid`):** `auto-fill` with 96px minimum
  unit and 8px gap; from `640px`, 140px units and 12px gap.
- **Rhythm:** page sections use `space-y-5`/`space-y-6`/`space-y-8`; cards
  use `p-4` (compact) or `p-5`/`p-6` (panels/dialogs); forms use `space-y-4`;
  inline button rows use `gap-2` or `gap-2.5`.

## Component Design

All primitives live in `frontend/src/components/ui/` unless noted. Prefer
these and Kumo over ad-hoc markup.

### Buttons

- Use Kumo `Button`. Standard height is `base` (36px), which is the app-wide
  default; the 26px `size="sm"` Kumo size is intentionally not used. Auth
  primary actions use the 48px `.auth-submit` black/white pill on white/black.
- Variants: `primary` (accent fill, white text) for the one main action per
  view; `secondary` for normal actions; `outline` for adjacent secondary
  actions (detail page actions); `ghost` for inline/quiet actions; `destructive`
  for irreversible confirmation buttons; `secondary-destructive` for row-level
  destructive triggers (clear records, delete row).
- Icons inside buttons are Phosphor icons at 14–16px (`size-3.5` / `size-4`)
  with `aria-hidden` and rely on the button's built-in gap — no manual
  `mr-*` spacing on new code.
- Busy buttons show a spinning `CircleNotch` and set `aria-busy`; disabled
  buttons keep readable contrast via Kumo's disabled state.

### Icon buttons

- `IconButton` takes a required `label` (used as `aria-label` and `title`).
  Desktop sizes are 32px (`sm`) / 36px (`md`); at `<640px` every icon button
  grows to a 40px hit target. Used for header menu/search, toolbar actions,
  filter/date popover triggers, and dialog close.

### Forms and inputs

- Use Kumo `Input`, `Select`, `Checkbox`; do not introduce native `<select>`
  in new UI. Kumo controls default to 36px height and 8px radius.
- Every field has a visible label, associated via `htmlFor`/`id` (or Kumo's
  `label` prop). Placeholders are examples or hints, never the label.
- Labels use `.field-label` (13px/500, default ink). Helper text uses
  `.field-hint` (12px subtle). Error text uses `text-kumo-danger`.
- Auth fields (`PasswordInput`, login username/TOTP) are 48px tall,
  `rounded-xl` (12px), with a visible label and a 36px in-field password
  visibility toggle. Password fields get `autoComplete` and toggles expose
  `aria-pressed`.
- Search uses a 36px Input + 36px primary button in a sticky row; the wrapper
  carries `role="search"` with an accessible name distinct from the input's
  name.
- Multi-field creation forms use a 1–3 column responsive grid with labels
  above each control (passkeys, API keys, users, sync).

### Cards, sections, and page headers

- `.card-surface` is `bg-kumo-elevated` + 1px `border-kumo-hairline` +
  `border-radius: var(--app-radius-md)` (12px). No default drop shadow.
- `Section` renders an optional 15px/600 heading, 12px subtle description, and
  a right-aligned action row that wraps on narrow screens. Sections own the
  `space-y-3` rhythm between heading and content.
- `PageHeader` is the standard route header: visible `h1`, optional
  description, optional action cluster. It uses `flex-wrap` and `items-start`
  so actions sit next to the title on wide screens and wrap below on narrow.
- `ConfirmDialog` is the shared confirmation surface: title, description,
  optional children, cancel, and confirm button with `loading`/`destructive`
  flags. Keep one confirmation pattern; do not hand-roll dialog footers.
- Toasts go through `useToast` (`success`, `info`, `error`, `show`). Never
  call Kumo's toast manager directly.

### Chips, badges, and pills

- `Chip` (rounded-full, 12px, 2px/8px padding) is for tags/statuses.
- `.filter-pill` is for selectable filters/categories: min-height 32px,
  rounded-full, 12px/500, hairline border, accent-soft selected state or the
  category fill style. Active category pills use the contrast-checked ink.
- `Badge` (Kumo) is for download job statuses: queued secondary, running
  info, completed success, cancelled neutral, failed error.
- Removable `FilterChip` has a 24px circular remove button with a 24px hit
  target and visible hover/focus.

### Navigation

- Sticky top header (56px): on `lg+` brand `Logo withText` + primary text
  navigation (icon + label) + secondary icon-only destinations + sign out. On
  `<lg` it is menu button + centered logo + search, with destinations in the
  mobile drawer.
- Active destinations use accent-soft background + accent ink; drawer active
  links use solid accent fill + contrast ink. Every active nav link sets
  `aria-current="page"`.
- `MobileDrawer` is a left sheet `w-[78vw] max-w-xs`, elevated surface with
  hairline right border, dialog semantics, Escape/backdrop close, body scroll
  lock, focus into the panel, and focus restore on close.
- `SettingsSidebar` (desktop) is collapsible groups with 32px group headers and
  36px items; mobile uses a two-level list → detail flow with a 36px back row.

### Gallery and reader components

- `GalleryCard` is a 3:4 cover (`rounded-xl`, hairline ring) over a fixed
  metadata block: 2-line clamped title, category + language/pages row, posted
  date. Hover lift/shadow only changes the cover; reading progress is a 4px
  accent bar at the bottom of the cover. Cover hover transitions use the
  compositor and respect reduced motion.
- The tag button on a card is a 32px circle over the cover; its popover is a
  224px elevated panel with `role="dialog"`, positioned within the viewport.
- `PageThumbnailGrid` uses 3:4 tiles with 1px hairline border, index badge,
  shimmer placeholder, and 20-per-page pagination.
- Reader chrome is the app-owned `ReaderToolbar` over comimi: floating top
  bar (glass only here, matching comimi's dock), 36px icon actions, panels
  anchored to the top bar with `max-height` scroll and `aria-haspopup`/
  `aria-expanded`. App panels: settings, shortcuts, page list. The reader
  respects the user's accent for `ToggleSwitch` and segmented controls.
- `ToggleSwitch` is the app-owned 44×24px switch (20px thumb) used in reader
  settings and settings toggles so the checked track follows `--app-accent`
  (Kumo's switch hard-codes blue).

### Loading, empty, and error states

- Route-level lazy loading uses `PageSkeleton`, which mirrors titles/actions
  and grid shapes instead of a full-screen spinner.
- Detail and list loading use the shared `Skeleton` shimmer
  (`.skeleton-shimmer`) shaped like the final content.
- `LoadingScreen` is reserved for full-viewport states (auth boot, reader,
  lazy auth routes). The spinner stays at the exact viewport centre; an
  optional message is absolutely positioned below it.
- `EmptyState` is a centred 48px hairline-bordered icon tile, optional title,
  concise message, and optional navigation action. It exposes `role="status"`.
- `ErrorState` uses a danger-tinted icon tile, message, and retry action
  (`role="alert"`). `ErrorBanner` is the inline alert with optional retry.

## Border Radius & Shadows

| Token | Value | Use |
| --- | --- | --- |
| `--app-radius-sm` | 8px (`0.5rem`) | Buttons, inputs, selects, icon buttons, tags |
| `--app-radius-md` | 12px (`0.75rem`) | `.card-surface`, gallery covers, page thumbs, popovers |
| `--app-radius-lg` | 16px (`1rem`) | Feature covers, reader panels, large tiles |
| `--app-radius-xl` | 20px (`1.25rem`) | Auth panel |
| `rounded-full` | 9999px | Pills, chips, switches, avatars/swatches |

Shadows:

| Token | Intended use |
| --- | --- |
| `--app-shadow-sm` | Subtle lift for icon tiles and cover frames |
| `--app-shadow-md` | Back-to-top button, hovered page thumbnail, skip link |
| `--app-shadow-lg` | True overlays: drawer, popovers, autocomplete lists, reader panels, auth panel |
| Kumo card/dialog shadows | Dialogs and Kumo overlays only |

Do not add shadows to standard cards, section containers, or table rows.
Hover elevation on a gallery cover is `var(--app-shadow-md)`, never a heavy
`shadow-2xl`. The auth panel keeps its own tuned shadow in `.auth-panel`.

## Icons & Illustrations

- Icon family: **Phosphor** (`@phosphor-icons/react`) only. Do not mix icon
  sets or inline emoji as controls.
- Sizes: 14px (`size-3.5`) for inline button/alert/status icons, 16px
  (`size-4`) for standard button and metadata icons, 20px (`size-5`) for
  header/nav/toolbar icons, 24px (`size-6`) for empty/error/logo marks.
- Weight: `regular` at rest, `fill` for active navigation, selected states,
  and emphasis (flag, bookmark, star). Use `bold` for compact action icons
  where strokes need to remain legible at 14–20px.
- Decorative icons set `aria-hidden`; icon-only controls always carry an
  accessible label. The logo is an inline SVG book mark using the accent
  stroke on a base-filled tile; `Logo withText` adds the 15px wordmark.
- There is no illustration library. Empty/error/loading states use a single
  Phosphor glyph in a bordered tinted tile, or the shared shimmer/skeleton.

## Responsive Design

Breakpoints follow Tailwind defaults plus the design's grid breakpoints:
`480px` (small gallery), `640px` (`sm`), `768px` (`md`), `1024px` (`lg`),
`1440px` (`xl`/wide), `1920px` (max gallery density).

- **Mobile (`<640px`):** single-column forms, sticky compact header with
  menu/logo/search, drawer navigation, 2-column gallery grid, 40px icon
  buttons, 44px back-to-top. Auth panel keeps 24px side gutters and 48px
  inputs. Reader top bar is edge-to-edge with bottom-rounded corners and
  safe-area top padding. Page header actions wrap under the title.
- **Tablet (`640–1023px`):** gallery grid 3–4 columns, detail cover sits
  beside info from `sm`, settings remains list → detail, page grids open to
  140px units, 3-column creation form fields.
- **Desktop (`≥1024px`):** brand + primary nav + secondary icon nav in the
  header; settings becomes a sticky 240px sidebar + content column; gallery
  detail cover is a fixed 220px column; reader top bar floats inset 24px with
  a 20px radius. Gallery grid reaches 5–7 columns as width allows.
- **Reflow, do not shrink:** use flex-wrap, `min-w-0`, `break-words`/
  `truncate` intentionally, and responsive grids. Long titles wrap in detail
  and clamp in cards. Job rows and dialogs wrap actions below content on
  narrow screens.
- **Safe areas:** header, drawer, reader topbar, and back-to-top account for
  `env(safe-area-inset-*)`.
- **Touch targets:** standard controls 36px; mobile icon buttons 40px;
  filter pills min-height 32px; auth controls 48px; chips/filter remove
  buttons 24–36px within a larger pill. Avoid controls smaller than 24px.

## Interaction States

- **Hover:** only where hover exists. CSS custom hover styles that transform
  elements (`.page-thumb-item`, `.filter-pill`) are wrapped in
  `@media (hover: hover)`; Tailwind hover utilities rely on the same caveat
  where relevant. Hover changes colour or tint first; lift is reserved for
  cover tiles and thumbnails.
- **Focus:** one visible focus language. A global `:focus-visible` outline
  (`2px solid var(--app-accent)`, offset 2px) covers links, buttons, and
  custom controls; Kumo inputs/selects keep their accent focus ring. Do not
  remove outlines without replacing them. `IconButton` and custom buttons
  expose the accent focus outline explicitly.
- **Active/pressed:** nav and filter pills use `aria-current`/`aria-pressed`
  plus accent fill or accent-soft background; pressed buttons use Kumo's
  active ring or a subtle recessed background; toggles slide the 20px thumb.
- **Disabled:** 50% opacity with `pointer-events-none` or `cursor-not-allowed`
  and no hover transform. Disabled reasons stay visible as helper text.
- **Loading:** spinners (`CircleNotch` / Kumo `Loader`) accompany `aria-busy`
  on the acting control; content swaps use skeletons so layout does not jump.
- **Motion:** page enter and settings transitions are pure CSS transform/
  opacity keyframes (compositor-only). Overlay/panel entrance uses a short
  spring/tween. `prefers-reduced-motion: reduce` globally collapses animation
  and transition durations, disables `.reader-panel-enter` and
  `.reader-segment-indicator` transitions, and makes back-to-top scroll
  instant.
- **Transitions:** 150ms colour/transform for controls; 200ms route enter;
  220ms drawer tween; 0.6s reader spring for the existing reader chrome.
  Animations never drive layout properties.

## Accessibility

- **Landmarks and headings:** `header`, `main#main-content`, `nav` with
  `aria-label`, one visible `h1` per route. `AppLayout` provides a skip link
  ("跳到主要内容") that becomes visible on focus.
- **Keyboard:** Global focus-visible outline for all interactive controls.
  Mobile drawer closes on Escape, focuses the panel, and restores focus on
  close. Reader keyboard map (`F`, `M`, `C`, `P`, `Esc`, arrows, space)
  ignores typing in inputs and modified shortcuts; panels toggle with
  `aria-expanded`.
- **Labels and ARIA:** icon-only buttons require `label`; all inputs have
  visible programmatic labels; switches use `role="switch"` +
  `aria-checked`; search results count uses `aria-live="polite"`; empty and
  error states use `role="status"` / `role="alert"`; dialogs keep
  `Dialog.Title` and `Dialog.Description`; tag popover uses `role="dialog"`.
- **Contrast:** body ink uses Kumo default/subtle tokens; meaningful metadata
  never uses `text-kumo-inactive`. Category pills compute black/white ink for
  ≥ 4.5:1. Accent fills choose white or dark contrast ink by WCAG luminance
  (`accentContrast`, `readableInkOn`). Error/warning/success roles use Kumo
  semantic pairs.
- **Colour is not the only signal:** categories also carry labels; active
  nav/filter uses background + weight/pressed state; status uses text badges;
  reading progress pairs the bar with numeric progress where shown.
- **Motion and zoom:** respects reduced motion; layout uses `dvh`, flex-wrap,
  and fluid grids down to 320px without horizontal scrolling.
- **Language:** document language is `zh-CN`; all product copy is Chinese
  except technical identifiers (cookie keys, API Key), ExHentai category
  names, and the Manga Reader wordmark.

## Design Do's and Don'ts

**Do**

- Put the page title and its description in `PageHeader` on every non-auth,
  non-reader route; keep auth/detail `h1` visible.
- Use Kumo primitives + `components/ui` (`PageHeader`, `Section`,
  `ConfirmDialog`, `ToggleSwitch`, `EmptyState`, `ErrorState`, `Skeleton`,
  `IconButton`, `Logo`, `Chip`) before writing new one-off controls.
- Let the accent mark primary action, active state, focus, and progress only.
- Use 1px `border-kumo-hairline` and surface tint to separate layers.
- Give every form field a visible label and real help/error text.
- Design mobile by reflowing: wrap action rows, stack fields, grow hit targets
  to 40px+.
- Use compositor-only motion and respect `prefers-reduced-motion`.
- Keep `aria-label`, `aria-expanded`, `aria-busy`, `aria-pressed`, and
  `aria-current` accurate when changing a control.

**Don't**

- Do not hide page headings with `sr-only` or rely on the nav bar to identify
  the current page.
- Do not use the 26px Kumo `Button size="sm"` or shrink mobile icon buttons
  below 40px; do not create icon-only controls without a label.
- Do not add decorative gradients, glassmorphism, glows, or large drop
  shadows to cards and panels.
- Do not use placeholder text as the only label; do not rely on colour alone.
- Do not write raw palette classes (`text-red-500`, `text-amber-600`,
  `accent-blue-500`, `bg-blue-500`) for semantic UI; use tokens.
- Do not hand-roll a second switch, dialog footer, spinner, empty state, or
  toast variant — reuse the shared primitives and keep the accent consistent.
- Do not animate width/height/filter on scroll-heavy grids; do not let route
  transitions block the compositor.
- Do not add a new icon family, font, or heavy dependency for visual polish.

## Implementation Map

- Tokens, base typography, focus language, `.card-surface`, `.field-label`,
  `.filter-pill`, grid and reader CSS: `frontend/src/index.css`
- Theme and accent runtime: `frontend/src/context/ThemeContext.tsx`,
  `frontend/src/lib/accent.ts`
- Shared UI primitives: `frontend/src/components/ui/`
- Layout, nav, drawer, skeleton: `frontend/src/components/layout/`
- Auth shell and password field: `frontend/src/components/auth/`
- Gallery, search, settings, reader components:
  `frontend/src/components/{gallery,search,settings,reader}/`
- Category fill/ink tokens: `frontend/src/domain/gallery/categories.ts`
- Reference design analyses: https://github.com/VoltAgent/awesome-design-md
