# Admin panel localization

Status: done

## Problem Statement

Chinese UI literals, dynamic messages and server-provided labels remain visible when administrators select another panel language. Localization must cover the panel and ecology editor while preserving existing functionality, API compatibility, translations and raw data.

## Solution

Use explicit translation keys for panel and ecology controls, provide localization metadata for administrator-facing API responses, and localize configuration warnings. Preserve Chinese source wording and keep user content separate from translated UI text.

## User Stories

1. Administrators use the panel in zh/en/ru/ja/fr, including shared dialogs, validation, API errors and the ecology editor.
2. Administrators retain activity, hotspot and water editing, autosave, water selection, drafts and current navigation behavior.
3. Names, message bodies, audit details, location IDs, fish IDs and canonical rule terms retain their original values when displayed or saved.
4. Existing manually edited translations remain intact, and Chinese UI wording and punctuation match the source being localized.
5. Dashboard configuration warnings use the supported request language without changing security checks or anonymous access boundaries.

## Implementation Decisions

### Panel and ecology editor

- Preserve existing routing, water selection, editing tools, autosave and draft handling.
- Preserve happy-hour activation state, daily-duration settings, reset controls and audit filtering. Localize their labels, confirmations and API validation messages using the current source wording.
- Use explicit translation keys across the SPA shell, shared widgets, dashboard, players, tuning, mail, shop, audit, documents, event gifts, hooks, bait, rules, zones and waters.
- Localize dynamic messages, input labels, native confirmations and the embedded ecology editor's controls, diagnostics, picker and validation.
- Preserve raw identities in requests, exports and comparisons. Translate display labels separately from stored terms and external content.
- Reuse existing dictionaries and preserve their existing values. Check explicit and text-based consumers before removing obsolete keys. Translate known legacy labels explicitly; DOM construction and page updates preserve literal text and attributes.
- Generate embedded locale resources with `tools/gen_admin_i18n.py`, preserving message variables and whole-message templates.

### Administrator API messages and skill names

- Add `error_key` and `error_vars` to localized API errors while retaining the existing error text for other API consumers. Resolve the metadata through shared frontend request handling.
- Localize server-produced UI labels, including bait verdicts, without changing business operations or transaction boundaries.
- Return stable `name_key` values in the player-detail response. Use dedicated `admin.skills.*` keys for all 11 known categories and a translated generic label containing the ID for unknown categories. Retain the Chinese `name` field at the HTTP boundary for the legacy panel and existing API consumers, deriving it from the same catalog.
- Copy existing skill translations into the dedicated namespace. Remove the six obsolete `admin.players.skill_*` category keys, retaining unrelated keys still used elsewhere.
- Include event reward validation and icon archive validation in structured API errors. Translate shared game-server mail-attachment validation sentences at the frontend API boundary, including nested diagnostics and aggregated failures, without translating captured item IDs or changing validation rules. Return separate attachment diagnostics in `error_messages` while retaining the original joined `error` text for existing consumers.
- Identify store and fish-zone validation failures by stable store-layer codes. Map those codes to locale keys and variables at the HTTP boundary, preserving the original error text and validation conditions. Keep the existing HTTP restriction on sea-zone editing.
- Localize record-restoration grade and weight diagnostics through parameterized legacy templates, preserving raw fish IDs. Include missing membership profiles in structured store errors and missing activity snapshots in the ecology error dictionary.

### Configuration warnings

- Embed zh/en/ru warning catalogs in `internal/config` through the existing `internal/i18n` catalog.
- Expose `Admin.WeakWarningsForLanguage`; keep `WeakWarnings` for console callers and retain Chinese fallback for unsupported languages.
- Use the existing dashboard request-language resolver. Preserve warning conditions, configuration hints, JSON shape and the boundary between anonymous warnings and authenticated statistics.

### Chinese source preservation

- Preserve wording, punctuation and dynamic expressions at each use site. Give distinct source labels dedicated keys even when their translations in other languages coincide.
- Preserve the source text of tuning skill labels, spawn-mode notifications, attachment-only mail descriptions and formatted diagnostics, including parentheses and colons.
- Compare localized Chinese output against the source during extraction. Use focused browser tests for UI behavior; a separate snapshot of catalog wording is not required.

## Testing Decisions

- Check explicit frontend key coverage, identical locale key sets, message-variable parity and generated-resource consistency.
- Run `make ui-test` over all `internal/admin/*_test.cjs` files, including resource checks. Browser fixtures require Node 24, Playwright and `RF4_TEST_BROWSER` pointing to Chromium/Edge.
- Exercise actual browser modules. Cover dashboard statistics and signed-out behavior, locale-sensitive number formatting, known and unknown skill keys, mail templates and draft cancellation.
- Share a UI-localization assertion across fixtures. Exclude only explicitly listed raw fixture strings; verify that Chinese user data is accepted and an untranslated UI caption is rejected.
- Exercise raw names, item/fish names, mail text, text attributes and dynamically inserted text that collide with UI labels such as the Chinese words for Save, Delete and Close. Check them after DOM updates in all five languages.
- Verify both skill fields through the actual player-detail handler and render the legacy skill fixture with the compatible response shape. Check event validation metadata through HTTP and icon validation metadata through the error encoder. Exercise attachment errors through the browser API helper, including nested failures and raw IDs that match UI labels.
- Check shop and fish-zone rejection responses for localization metadata and absence of writes. Check sea-zone validation metadata separately from the HTTP editing restriction. Compare every mail-validation format, including shared bundle helpers, with the Chinese attachment translation templates; fail on missing, changed or obsolete formats, including punctuation changes.
- Apply the format-consistency check to record-restoration diagnostics. Exercise rejected record weights and grades, missing membership profiles and missing activity snapshots through HTTP and the browser API helper in every supported language.
- Exercise ready and active happy-hour states in the profile and sidebar, reset cancellation and confirmation, and raw reset request IDs in all five languages. Retain the daily-duration save test and HTTP validation tests.
- Exercise ecology views, picker, diagnostics and error localization in every panel language. Test editing, autosave, water painting and explicit saving once in a non-Chinese locale, asserting canonical request values and rejecting unexpected API calls. Wait for save requests directly.
- Keep HTTP/SQLite tests for the full skill-category mapping and JSON contract. Cover configuration-warning branches, strong credentials, language selection by query/cookie/Accept-Language, fallback and anonymous dashboard boundaries in Go tests.
- Retain behavior regressions for authentication, drafts, shop edits, bait rules and zones. Wait for shop filter reloads before editing the replacement table. Theme-persistence fixtures use reduced motion; existing layout and side-page suites cover animation behavior.
- Run Go tests, vet, build and documentation checks.

## Out of Scope

Game protocol, game mechanics, authentication rules, database schemas or migrations, static database contents, launcher UI, translating external documents or user content, replacing the legacy HTML fixture, and adding configuration-warning languages beyond zh/en/ru.

## Validation

- `make ui-test`: 267 passed, zero failures or skips.
- `go test ./...`, `go vet ./...`, `go build ./...`: passed.
- `go run ./tools/doccheck`: issues=0, notes=0.
- `python -X utf8 tools/gen_admin_i18n.py --check`: generated resources match; 2165 keys per panel language and 102 whole-message templates.
- Existing translations are retained where source text is unchanged; happy-hour descriptions follow the current source behavior. The Chinese wording of extracted frontend and server messages is preserved.
- Browser verification uses synthetic data; manual testing against a running game server and real player saves has not been performed.
