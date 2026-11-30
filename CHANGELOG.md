# Changelog

## Unreleased

### Breaking (2.0.0)

- Tareas con un nivel de subtareas: `TodoTask` añade `parent_id`, `position`,
  `children_total`, `children_open` y `children_done`. `parent_id: null`
  identifica una raíz y una subtarea no puede tener hijos.
- Orden manual persistente con `position`; `GET /v1/todos` y las vistas
  Markdown usan `sort=position` por defecto. `sort=due` conserva el orden
  anterior.
- Nuevo `POST /v1/todos/tasks/{id}/move` con
  `{"parent_id": <string|null>, "position": <integer>}`, `If-Match`, `428` y
  `412`. `PATCH` ya no puede cambiar la jerarquía ni el orden.
- `DELETE /v1/todos/tasks/{id}` devuelve `409 has_children` si la tarea tiene
  subtareas; no hay borrado en cascada.
- `schema_version` pasa a 2 en `/v1/todos`, `/v1/todos/tags` y el store. Los
  ficheros `schema_version: 1` se migran sin pérdida de tareas al primer
  guardado; un servidor 1.x no puede leer un fichero v2.
- Los clientes deben dejar de reordenar localmente y honrar `position`; el
  plugin y la web necesitan una actualización mayor para mostrar el árbol.
- Para reconstruir el árbol, pedir `status=all` y agrupar por `parent_id`
  respetando `position`. En respuestas filtradas, un `parent_id` ausente se
  trata como raíz. Borrar una raíz exige borrar antes sus subtareas.

### Decisions

- 2026-11-29 — Auth v2: login con usuario/contraseña + JWT. Kindle KOReader
  usa un JWT de dispositivo de 90 días en `hnmd_api_key` (sin refresh); la
  web/PWA y el wrapper Capacitor usan access de 1 h + refresh opaco de 30 días
  (7 días para web). Todos los tokens llevan `sid` para revocación por
  dispositivo y `ver` para invalidación global. `API_KEYS` queda deprecado y se
  elimina en 3.0.0. La app Android nativa (`2026-11-26-kh-android`) queda
  deprecada; el móvil soportado es el wrapper Capacitor del cliente web.

### Added

- Subtareas de un nivel y orden manual: `parent_id`, `position`, progreso
  `children_*`, `POST /v1/todos/tasks/{id}/move`, render Markdown anidado,
  migración v1→v2, `sort=position|due` y `409 has_children`.
- A3: endpoints de autenticación cableados sobre `internal/auth`:
  `GET /v1/auth/config`, `POST /v1/auth/login`, `POST /v1/auth/refresh`,
  `POST /v1/auth/logout`, `POST /v1/auth/logout-all`, `GET /v1/auth/me`,
  `GET|POST /v1/auth/devices` y `DELETE /v1/auth/devices/{id}`. El middleware
  acepta JWT y, en modo dual, la API key legacy; el rate limit devuelve `429`
  con `Retry-After`.
- OpenAPI 1.10.0 define `GET /v1/auth/config`, `POST /v1/auth/login`,
  `POST /v1/auth/refresh`, `POST /v1/auth/logout`,
  `POST /v1/auth/logout-all`, `GET /v1/auth/me`, `GET|POST /v1/auth/devices`
  y `DELETE /v1/auth/devices/{id}`.
- Schemas `AuthConfigResponse`, `LoginRequest`, `LoginResponse`,
  `RefreshRequest`, `RefreshResponse`, `LogoutRequest`, `MeResponse`,
  `CreateDeviceRequest`, `DeviceTokenResponse`, `DeviceSession` y
  `DeviceListResponse`.
- `GET /v1/auth/config` es público y permite descubrir si la autenticación
  está activa y qué métodos acepta antes de tener token.
- Respuestas `401` con `invalid_credentials`, `token_expired` o
  `invalid_token`; `429 rate_limited` con `Retry-After`; `413` para cuerpos de
  login mayores de 4 KiB.

### Internal

- `internal/auth` (A1): hashing bcrypt con política 12–72 bytes y hash dummy,
  emisión/validación JWT HS256 con `sid`/`ver`/`token_use`, store atómico
  `auth.json` con refresh rotatorio y versión de credencial, y rate limiter
  con parseo de proxies de confianza. Sin endpoints cableados todavía.
- Configuración A2: `AUTH_MODE`, credenciales, `JWT_SECRET`/`JWT_SECRET_OLD`,
  TTLs, `AUTH_FILE`, `AUTH_TRUSTED_PROXIES` y
  `AUTH_MAX_CONCURRENT_PASSWORDS`; comando `hnmd hash-password`; healthcheck
  sin dependencia de `API_KEYS[0]` en modo JWT-only. A3 cablea los endpoints.

### Technical debt

- **A6 diferida:** el backend queda en `AUTH_MODE=dual`. La retirada de
  `API_KEYS`, `PROTECT_HEALTH`, el modo legacy y OpenAPI 3.0.0 se hará cuando
  web y Kindle estén confirmados en JWT/device token y exista una ventana de
  compatibilidad. `auth.json` y los device tokens no cambian.

### Deprecated

- `API_KEYS`: se sigue aceptando en el modo dual 1.10.0; se elimina en 3.0.0.
- `PROTECT_HEALTH`: se retira en 3.0.0; `/health` queda público para que el
  healthcheck del contenedor no dependa de credenciales.

### Security

- Plan: bcrypt cost 12 (o Argon2id), access JWT de 1 h, refresh opaco rotatorio
  de 30 d, device JWT de 90 d, `sid` para logout/revocación por dispositivo,
  `ver` para invalidación global, rate limit de login y
  `Cache-Control: no-store` en respuestas de auth.
- `auth.json` guarda solo hashes de refresh tokens y metadatos de sesión;
  permisos `0600`, escritura atómica y `.bak`.

### Migration for clients

- **Kindle KOReader:** generar un device token desde la web/PWA y pegarlo en
  `hnmd_api_key`; no hay refresh ni contraseña en el dispositivo. El campo se
  mantiene por compatibilidad, aunque la etiqueta pasa a “Device token”.
- **Web/PWA + Capacitor:** sustituir la API key por login. El access vive en
  memoria; el refresh se guarda en `SecureStorage` (nativo) o `localStorage`
  (web). Ante `401 token_expired`, refrescar una sola vez y reintentar.
- **Android nativo:** deprecado; no se actualiza.
- Durante 1.10.0 la API key actual sigue funcionando en modo dual.

### Fixed

- `GET /v1/todos/tags` now returns `"tags": []` instead of `"tags": null` when there are no tags (empty store, all tasks untagged, or `offset` past the end), matching `TodoTagsResponse`.
- Task `text` (300) and `title` (200) limits are now counted in characters (Unicode code points), not bytes, matching the OpenAPI `maxLength` contract. Accented text and emoji are no longer rejected early.
- Added contract-test cases for empty task lists so `null` arrays are caught by schema validation.

## 1.9.0 — 2026-11-28

Shopping is now JSON-only. No task or article endpoint changed.

### Removed

- `GET|HEAD /v1/shopping.md`
- `GET|HEAD /v1/shopping/tags/{tag}.md`
- `GET /v1/shopping/top`
- The OpenAPI tags `shopping-content` and `shopping-index` and the `ShoppingMarkdown*`/`ShoppingTagMarkdown*` response components.
- The `SHOPPING_CURRENCY` environment variable.

### Changed

- `/v1/shopping` and `/v1/shopping/tags` remain the source of truth for the shopping list; the KOReader plugin renders the list from the JSON.
- The shopping currency is fixed to `MXN` (Mexican pesos). `price_minor` is in Mexican centavos and `ShoppingItem.currency` is always `MXN`.
- CRUD, bulk create/update, clear-purchased, `ETag`/`304`, pagination, totals and `If-Match` are unchanged.
- The OpenAPI document is version `1.9.0`.

### Migration for clients

- Replace downloads of `/v1/shopping.md` and `/v1/shopping/tags/{tag}.md` with `GET /v1/shopping` (and `GET /v1/shopping/tags` for counters).
- Remove any dependency on `/v1/shopping/top`; shopping entries are no longer published through the KindleHome index.
- Treat `currency` as the fixed value `MXN` and format `price_minor` as Mexican centavos.
- Existing JSON fields and write semantics are unchanged, so CRUD and bulk clients need no changes.

### Migration for operators

- Remove `SHOPPING_CURRENCY` from deployments; it is no longer read.
- Existing `price_minor` values are relabeled as `MXN` on load. The server does not convert amounts; convert or reset the data if the stored numbers were entered in another currency.

## 1.8.0 — 2026-11-28

Shopping list module. No existing endpoint changed shape.

### Added

- `/v1/shopping`, `/v1/shopping.md`, `/v1/shopping/tags`, `/v1/shopping/tags/{tag}.md` and `/v1/shopping/top` for JSON and Markdown views, with the same ETag/`304`, gzip, CORS, pagination and `X-Request-ID` behavior as todos.
- `POST /v1/shopping/items`, `GET|PATCH|DELETE /v1/shopping/items/{id}`, `POST|PATCH /v1/shopping/items/bulk` and `DELETE /v1/shopping/purchased`.
- Shopping items support `quantity`, `unit`, `price_minor`, server-wide `currency`, optional `due_date`, `purchased` and `purchased_at`.
- Global `counts` and `totals` (`open_minor`, `purchased_minor`, `total_minor`, `unpriced_open`) in the shopping indexes.
- Markdown grouped by the first tag (aisle), with a `## Sin etiqueta` section and a `## Comprados` section when `status` is not `open`.
- `shopping_item_count` in `/v1/status`.
- Configuration: `SHOPPING_FILE`, `SHOPPING_MAX_ITEMS`, `SHOPPING_CURRENCY`, `SHOPPING_TIMEZONE` and `SHOPPING_ALLOW_INSECURE_WRITES`.

### Changed

- `StatusResponse.shopping_item_count` is now a required field.
- Shopping bulk operations are idempotent and intentionally do not use `If-Match`; individual `PATCH`/`DELETE` still require it.
- The OpenAPI document is version `1.8.0`.

### Migration for clients

- Use `purchased`/`purchased_at` instead of `done`/`done_at` for shopping items.
- `price_minor` is the total estimated line amount in the minimum unit of `currency`; `currency` is server-wide and read-only.
- Send `If-Match` on individual shopping `PATCH`/`DELETE`; expect `428` when missing and `412` with `current_revision` when stale.
- Treat bulk responses as idempotent: `unchanged` items keep their revision and `not_found` is not an HTTP error.
- `GET /v1/shopping/top?tags=true` returns `type: "shopping"` with IDs `shopping` and `shopping-tag-<tag>`.

### Migration for operators

- Shopping items live in `SHOPPING_FILE` (default `<DATA_DIR>/shopping.json`) with a `.bak` copy. Only one server instance should write the file.
- Set `SHOPPING_CURRENCY` before creating items if the default `EUR` is not correct; it is applied to the whole store on load.
- When auth is disabled, shopping writes return `403` unless `SHOPPING_ALLOW_INSECURE_WRITES=true`.

## 1.7.0 — 2026-11-27

Hardening release: security, observability, tooling and two contract bugs. No endpoint was removed or renamed.

### Fixed

- Task responses (`POST`, `GET`, `PATCH /v1/todos/tasks...`) again return `ETag: "<revision>"` as documented. A content hash used to overwrite it, so sending the received `ETag` back in `If-Match` failed with `400`.
- `SCRAPE_TIMEOUT` and `HN_TIMEOUT` with invalid values no longer silently disable HTTP timeouts, and `REFRESH_INTERVAL=0s` no longer panics. All three must be positive durations, otherwise startup fails.
- Shutdown now cancels an in-flight refresh and waits for the refresher to stop.

### Security

- Go 1.27.4 (module and Docker image) fixes GO-2026-6859 in the standard library `net/http`.
- `golang.org/x/net` v0.62.0 and `golang.org/x/text` v0.43.0 fix three vulnerabilities reachable from the HTML pipeline that parses arbitrary pages (GO-2026-6866, GO-2026-6860, GO-2026-5970).
- Every response carries `X-Content-Type-Options: nosniff`, so browsers never reinterpret Markdown or JSON with third-party content as HTML.
- The article scraper refuses to connect to non-public addresses (loopback, private, link-local, CGNAT, cloud metadata and reserved ranges), checked on the resolved IP at dial time. It only follows `http`/`https`, at most 5 redirects, and ignores proxy environment variables.
- `content_error` now holds stable codes such as `fetch_failed`, `fetch_timeout` or `upstream_status_404` instead of raw Go errors, which could expose internal addresses. Details go to the server log.

### Added

- Structured logging with `log/slog` (JSON by default), configured with `LOG_LEVEL` and `LOG_FORMAT`.
- One access-log line per request with `request_id`, `route`, `status`, `bytes` and `duration_ms`.
- `X-Request-ID` on every response: a valid incoming value is reused, otherwise one is generated. It is allowed and exposed through CORS.
- Panic recovery: a handler panic returns `500 internal_error` JSON and is logged with its stack trace.
- `server healthcheck` subcommand and a Docker `HEALTHCHECK` for the distroless image; the image embeds its version through `--build-arg VERSION`.
- Makefile (`make check`), `.golangci.yml`, GitHub Actions CI (gofmt, vet, golangci-lint, race tests, govulncheck, Docker build) and an OpenAPI contract test.
- `HEAD /v1/top`, with the same headers as `GET` and no body.
- `TOP_N` (default `20`) and `MAX_CONCURRENCY` (default `6`) environment variables.
- `/v1/status` reports `last_refresh_error` and `last_refresh_error_at` when the latest refresh failed, including during warm-up.

### Changed

- Configuration is loaded by `internal/config`; all invalid variables are reported at once, and invalid booleans now log a warning instead of being ignored silently.
- Gzip skips bodies under 256 bytes (they would grow) and reuses writers and buffers through a pool.
- `internal/api/todo.go` split into smaller files and duplicated response-trimming loops unified; no behavior change.
- Log output is now JSON on stderr instead of plain text lines. Use `LOG_FORMAT=text` for the human-readable format.
- The warm-up `503` uses a fixed `Retry-After: 15` instead of the full refresh interval.
- The Hacker News client sends a `User-Agent`.

### Migration for clients

- Treat `content_error` as an opaque code; the previous free-form text (`fetch: ...`, `item unavailable`) is gone.
- Send the task `ETag` back verbatim in `If-Match`; it is the revision again (`"3"` or `W/"3"`). Clients that worked around the old hash can drop the workaround.
- Responses under 256 bytes are no longer gzipped; `Vary: Accept-Encoding` is still sent.

### Migration for operators

- Logs are JSON on stderr; set `LOG_FORMAT=text` to keep plain lines.
- `REFRESH_INTERVAL`, `SCRAPE_TIMEOUT`, `HN_TIMEOUT`, `TOP_N`, `MAX_CONCURRENCY`, `LOG_LEVEL` and `LOG_FORMAT` now fail startup when invalid; all problems are reported at once.
- The scraper no longer fetches private or internal addresses. If you relied on capturing intranet pages, they now show `content_error: fetch_blocked`.
- Building from source requires Go 1.27.4.

## 1.6.0 — 2026-11-27

### Added

- CORS support with an origin allowlist configured through `CORS_ORIGINS`. Defaults are `web`, `http://localhost:5173`, `https://localhost` and `capacitor://localhost`; setting the variable replaces the defaults and `*` is ignored.
- `OPTIONS` preflight returns `204` before authentication, allowing `Authorization`, `Content-Type`, `If-Match` and `If-None-Match`, exposing `ETag`, `Retry-After` and `Location`, and adding `Vary: Origin`.
- Conditional reads for `GET /v1/todos` and `GET /v1/todos/tags`: send `If-None-Match` with the weak `ETag` to receive `304 Not Modified` with `ETag`, `Last-Modified` and no body.

### Fixed

- The `ETag` of `/v1/todos` and `/v1/todos/tags` no longer changes on every request: `generated_at` is now the store's `LastModified()` timestamp instead of a per-request clock value. The validator still changes when tasks or filters change the payload.

### Changed

- `GET /v1/todos` and `GET /v1/todos/tags` now use `Cache-Control: private, no-cache` instead of `no-store`. Task responses, task Markdown, `/v1/status` and error responses keep `no-store`.
- `openapi.yaml` version is now `1.6.0` and documents the CORS policy, the 304 responses and the updated cache directives.

### Migration for clients

- Revalidate the todo and tag indexes with `If-None-Match`. On `304`, keep the existing local index; a pagination page is identified by its own `ETag`.
- Do not treat `generated_at` in these two indexes as the wall-clock response time. It is the last store modification time and is stable between writes.
- Browser clients may call the API from the default origins above; add others through `CORS_ORIGINS`. Preflight does not require an API key.

## 1.5.0 — 2026-11-24

Breaking and contract changes. Android clients should be updated before enabling this version in production.

### Added

- `GET /v1/status` reports readiness, version, auth state, snapshot metadata, todo count and server time. It is protected by the same bearer key as `/v1` when `API_KEYS` is set.
- Conditional reads for `GET /v1/top` and `GET|HEAD /v1/articles/{itemId}.md`: send `If-None-Match` with the returned weak `ETag` to receive `304 Not Modified`.
- Gzip responses with `Vary: Accept-Encoding` on all endpoints.
- Offset pagination on `GET /v1/top`, `GET /v1/todos` and `GET /v1/todos/tags`:
  - `offset` (default 0), `limit` (default 20 for top, 100 for todos/tags; max 30 and 500 respectively).
  - Responses add `offset`, `limit`, `has_more` and `next_offset`.
- `tz` query parameter on todo endpoints and `TODO_TIMEZONE` server setting (default `UTC`) for due-date filtering, counters and Markdown rendering.
- Optional `id` on `POST /v1/todos/tasks` for idempotent creation.

### Changed

- ETags on `/v1/top` and articles are weak (`W/"..."`) and are now real validators. Gzip preserves the weak validator.
- `GET /v1/top` and article responses use `Cache-Control: private, no-cache` instead of informational-only cache headers.
- `PATCH` and `DELETE /v1/todos/tasks/{id}` now require `If-Match` with the current task revision (strong or weak ETag, a comma-separated list, or `*`).
  - Missing header returns `428 precondition_required`.
  - Stale revision returns `412 revision_conflict` with `current_revision` and the current strong `ETag`.
- `POST /v1/todos/tasks` with an existing `id` returns `200` and the stored task instead of creating a duplicate.
- All errors share one JSON shape: `error`, `message`, and optional `field`, `item_id`, `task_id`, `retry_after_seconds`, `current_revision`.
- Unsupported methods return `405` with `error: "method_not_allowed"` and an `Allow` header.
- Task `Last-Modified` values use a monotonic store timestamp and no longer move backwards when the last task is deleted.

### Migration for clients

- Store the `ETag` returned with each task and send it as `If-Match` on the next `PATCH` or `DELETE`. For a forced overwrite, send `If-Match: *`.
- On `412`, read `current_revision`, refresh the task and retry only if the change is still intended.
- On `304`, keep the existing local top index or article body; do not delete local files.
- When paginating, follow `next_offset` while `has_more` is true. Treat `truncated: true` without `has_more` as a 128 KiB cap trim.
- For due dates, pass the device timezone as `tz` if it differs from the server's `TODO_TIMEZONE`.
- For safe retries of task creation, generate a client-side `id` and send it with `POST`.
