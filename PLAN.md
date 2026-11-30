# Plan — hnmd 1.10.0 / 3.0.0 (auth con usuario/contraseña y JWT)

Estado: contrato 1.10.0 publicado en `openapi.yaml` y validado con `kin-openapi`
(2026-11-29). A1–A5 completadas y verificadas (2026-11-30): auth core,
config/CLI, endpoints duales, web/PWA y device token en Kindle. Implementación
pendiente: A6 (deuda técnica diferida) y A7 (hardening final).

## Objetivo

Sustituir la API key fija por login con usuario y contraseña, emitiendo JWT de
acceso y tokens de dispositivo, sin romper la compatibilidad con Kindle
KOReader ni con la web/PWA (incluido el wrapper Capacitor).

## Alcance y clientes

- **Kindle KOReader:** `POST /auth/login` con `device=true` → JWT de dispositivo
  de 90 días, guardado en el campo actual `hnmd_api_key`. Sin refresh y sin
  guardar la contraseña. El token se puede generar desde la web/PWA o por CLI.
- **Web/PWA + Capacitor:** login normal → access JWT de 1 h + refresh opaco de
  30 d (7 d para web). Access en memoria; refresh en `SecureStorage` en nativo y
  `localStorage` en navegador. Refresh single-flight en el wrapper de `fetch`.
- **Android nativo (`2026-11-26-kh-android`):** deprecado. No entra en la
  migración; el wrapper Capacitor usa el cliente web.
- **Backend:** single-user. Los datos de tareas y compras siguen siendo
  globales; no hay multi-tenant.

Fuera de alcance: multi-usuario, OAuth device authorization flow, cookies
`HttpOnly` para la web y permisos por usuario.

## Decisiones

- Login con `username`/`password`; hash bcrypt cost 12 (Argon2id como
  alternativa). Comparación en tiempo constante y hash dummy para usuarios
  inexistentes.
- Access JWT HS256 con secreto de ≥32 bytes; `JWT_SECRET_OLD` para rotación.
  Claims `iss`, `sub`, `aud`, `iat`, `nbf`, `exp`, `jti`, `sid`, `ver` y
  `token_use`.
- Refresh token opaco de 32 bytes, guardado hasheado en `auth.json`; rotación
  con ventana de gracia de 60 s y revocación de familia ante reutilización.
- Todos los tokens llevan `sid`; el middleware comprueba la sesión activa para
  permitir logout y revocación por dispositivo. `ver` invalida todo al cambiar
  la contraseña o ejecutar `logout-all`.
- `auth.json` es la fuente de verdad de sesiones (permisos `0600`, escritura
  atómica y `.bak`). Si se pierde, todas las sesiones quedan inválidas.
- `GET /auth/config` público para que los clientes descubran si auth está
  activa sin tener token.
- `API_KEYS` sigue aceptándose en 1.10.0 (modo dual) y se elimina en 3.0.0.
- `/health` queda público; `PROTECT_HEALTH` se retira en 3.0.0.
- Rate limit de login por IP y por usuario, con `AUTH_TRUSTED_PROXIES` en CIDR
  (no un booleano de confianza).
- OpenAPI 1.10.0 es aditivo; 3.0.0 elimina `API_KEYS` y el modo legacy.

## Modelo de tokens

| Token | Formato | TTL | Estado | Revocación |
| --- | --- | --- | --- | --- |
| Access | JWT | 1 h | `sid`, `ver`, `token_use=access` | sesión `sid` + `ver` |
| Refresh | Opaco | 30 d (web 7 d) | hash en `auth.json`, `sid` | rotación/borrado |
| Device | JWT | 90 d | `sid`, `ver`, `token_use=device` | sesión `sid` + `ver` |

El middleware valida firma, `exp`, `iss`, `aud`, `ver`, `sub` y que el `sid`
siga activo. Un JWT con firma válida pero sesión revocada se rechaza.

## Fases

### A0 — Contrato y decisiones

- [x] `openapi.yaml` 1.10.0: `/auth/config`, `/auth/login`, `/auth/refresh`,
  `/auth/logout`, `/auth/logout-all`, `/auth/me`, `/auth/devices` y
  `/auth/devices/{id}`.
- [x] `bearerAuth` con `bearerFormat: JWT`; `security: []` en endpoints
  públicos; `401`, `429`, `413` y `400` documentados.
- [x] Schemas `AuthConfigResponse`, `LoginRequest/Response`,
  `RefreshRequest/Response`, `LogoutRequest`, `MeResponse`,
  `CreateDeviceRequest`, `DeviceTokenResponse`, `DeviceSession` y
  `DeviceListResponse`.
- [x] `ErrorResponse.error` amplía con `invalid_credentials`, `token_expired`,
  `invalid_token`, `auth_disabled` y `rate_limited`.
- [x] `CHANGELOG.md` y este `PLAN.md` actualizados.
- [x] `kin-openapi` valida el documento y el contract test sigue verde.

### A1 — `internal/auth`

- [x] `password.go`: bcrypt cost 12 (o Argon2id), política 12–72 bytes, dummy
  hash y comparación en tiempo constante.
- [x] `token.go`: emisión/verificación JWT, claims, `sid`, `ver`,
  `token_use`, `iss`/`aud` y leeway de 60 s.
- [x] `session.go`: store `auth.json` con refresh hasheado, rotación,
  gracia de 60 s, versión de credencial, revocación y límite de sesiones.
- [x] `ratelimit.go`: límites por IP/usuario y parseo de proxies de confianza;
  semáforo de bcrypt en `service.go`.
- [x] Tests unitarios con reloj falso y persistencia atómica.

### A2 — Config, CLI y healthcheck

- [x] `internal/config`: `AUTH_MODE`, `AUTH_USERNAME`,
  `AUTH_PASSWORD_HASH`, `JWT_SECRET`, `JWT_SECRET_OLD`, `JWT_ISSUER`,
  `JWT_AUDIENCE`, `JWT_ACCESS_TTL`, `JWT_DEVICE_TTL`, `AUTH_REFRESH_TTL`,
  `AUTH_WEB_REFRESH_TTL`, `AUTH_FILE`, `AUTH_TRUSTED_PROXIES` y `AUTH_MAX_CONCURRENT_PASSWORDS`.
- [x] `AUTH_MODE=legacy|dual|jwt` con validación estricta y warnings claros.
- [x] `hnmd hash-password` leyendo la contraseña por `stdin`.
- [x] Separar `AuthRequired()` de `JWTAvailable()`.
- [x] Corregir `healthcheck` para que no indexe `API_KEYS[0]` cuando el modo
  sea JWT-only; `/health` público.
- [x] Tests de configuración y del healthcheck sin panic.

### A3 — Endpoints y middleware dual

- [x] `internal/api/auth_handler.go`: login, refresh, logout, logout-all, me,
  devices y config.
- [x] `internal/api/auth_middleware.go`: JWT + API key legacy, `sid` activo,
  `WWW-Authenticate`, contexto de usuario y `Cache-Control: no-store`.
- [x] Router: rutas públicas de auth fuera del middleware protegido;
  `auth/config` público.
- [x] Rate limit de login/refresh con `429` y `Retry-After`.
- [x] `AUTH_MODE=dual`: API key y JWT conviven.
- [x] Tests de contrato para login, refresh, logout, me, devices, 401 y 429.

### A4 — Web/PWA + Capacitor

- [x] `authStore`: access en memoria, refresh persistido y `login/refresh/logout`.
- [x] `secureStore`: sustituir `apiKey` por `refreshToken`; `baseUrl` se queda.
- [x] `client.ts`: refresh single-flight ante `401 token_expired`, reintento
      único y logout si falla.
- [x] Onboarding/Settings: usuario/contraseña y “Dispositivos”.
- [x] Exclusión de `/auth/*` de la caché del service worker; CSP recomendada
      documentada para el hosting.
- [x] Tests de refresh concurrente y logout.

### A5 — Kindle KOReader

- [x] Renombrar la etiqueta `hnmd_api_key` a “Device token” y actualizar la
      ayuda; mantener la clave de configuración por compatibilidad.
- [x] Página “Dispositivos” en la web/PWA para crear y revocar tokens de
      Kindle.
- [x] Documentar el flujo de pegado del token y el error de sesión expirada.
- [ ] Opcional: diálogo “Sign in” que llame a `/auth/login` con `device=true`
      y guarde solo el token. **No necesario:** funciona el device token
      generado desde la web.
- [x] Smoke test del plugin contra el backend dual con device token generado
      desde la web.

### A6 — Cierre 3.0.0

**Estado: deuda técnica diferida (2026-11-30).** El backend queda desplegado en
`AUTH_MODE=dual` para no romper clientes antiguos. A6 se ejecutará cuando web y
Kindle estén confirmados en JWT/device token y exista una ventana de
compatibilidad.

- [ ] `AUTH_MODE=jwt` por defecto; eliminar `API_KEYS` y el modo legacy.
- [ ] Eliminar `PROTECT_HEALTH` y el código de API keys.
- [ ] Actualizar OpenAPI a 3.0.0, README, CHANGELOG y este PLAN.
- [ ] Actualizar despliegue NixOS/Docker con secretos y `auth.json`.
- [ ] Retirar tests/fixtures del modo API key y el flag `AUTH_MODE=legacy|dual`.
- [ ] Verificar que `auth.json`, `sid`/`ver` y los device tokens sobreviven al
  cambio; el registro de clientes debe ser JWT-only.
- [ ] Rollback documentado: volver a la imagen `1.10.0` y `AUTH_MODE=dual`
  manteniendo `API_KEYS` durante la ventana.

### A7 — Hardening y verificación

- [ ] `logout-all`, cambio de contraseña y revocación por dispositivo probados.
- [ ] Rotación de `JWT_SECRET` con `JWT_SECRET_OLD`.
- [ ] Matriz de pruebas: Kindle, navegador, Capacitor y `curl`.
- [ ] `go test ./...`, `go test -race ./...`, `make check` y validación OpenAPI.
- [ ] Revisión de logs: ni contraseñas ni tokens.

## Trunk-based development

- `main` siempre desplegable. El contrato entra primero; la implementación
  detrás de `AUTH_MODE=legacy`, luego `dual`, luego `jwt`.
- Ramas de vida corta (`feat/auth-core`, `feat/auth-endpoints`, etc.) y PRs
  pequeños; nada de una rama `auth` de semanas.
- Cada PR actualiza `CHANGELOG.md` en `## Unreleased` y, si cambia el contrato,
  `openapi.yaml` y sus tests.
- Orden de despliegue: backend `dual` → web/PWA → Kindle → backend `jwt` →
  eliminar legacy en 3.0.0.
- `PLAN.md` lleva las fases; `CHANGELOG.md` lleva decisiones y notas de
  migración.

## Verificación

- [x] OpenAPI 1.10.0 válido con `kin-openapi`.
- [x] `TestResponsesMatchOpenAPIContract` verde tras el cambio de contrato.
- [x] `go test ./...` y `go test -race ./...` (A1–A3).
- [x] `make check` (A1–A3).
- [ ] Matriz manual `curl`: login, refresh, logout, logout-all, device token,
      401, 429, 413 y `auth/config`.
- [ ] Matriz de clientes: Kindle, navegador y Capacitor.

## Riesgos aceptados

- `auth.json` es la fuente de verdad; si se pierde, todos los tokens quedan
  inválidos (fail closed).
- La web guarda el refresh en `localStorage`; se mitiga con CSP, rotación, TTL
  corto y logout. Si web y API pasan a ser same-origin, se migra a cookie
  `HttpOnly` + CSRF.
- Kindle guarda el device JWT en texto plano, igual que hoy guarda la API key;
  se mitiga con 90 d, nombre de dispositivo y revocación.
- Single-instance: rate limit y sesiones en memoria. Varias réplicas exigirían
  un store compartido.
- Rotar `JWT_SECRET` sin `JWT_SECRET_OLD` invalida access tokens, pero no los
  refresh; para revocar todo se usa `logout-all` o cambio de contraseña.

---

# Plan — hnmd 1.9.0 (shopping JSON-only)

Estado: completado (2026-11-28). El módulo de compras deja de generar Markdown y de publicar `/shopping/top`; el plugin KOReader pinta la lista desde `/v1/shopping`.

## Objetivo

Retirar la representación Markdown de compras sin tocar el JSON, el CRUD, las operaciones masivas, los totales ni la semántica de transporte.

## Cambios

- [x] Contrato 1.9.0: eliminar `/shopping.md`, `/shopping/tags/{tag}.md` y `/shopping/top`; retirar tags y responses asociados.
- [x] Eliminar rutas `Markdown`, `TagsMarkdown` y `Top` del router.
- [x] Eliminar `renderMarkdown`, `serveMarkdown`, `Top`, `topItem`, `absoluteURL` y `writeShoppingMarkdown`.
- [x] Eliminar `internal/shopping/render.go` y sus tests.
- [x] Mantener `/shopping`, `/shopping/tags`, CRUD, bulk, clear, paginación, ETag/`304` y `If-Match`.
- [x] Fijar la moneda del servidor a `MXN` y eliminar `SHOPPING_CURRENCY`.
- [x] Añadir test de regresión: las rutas retiradas responden `404`.
- [x] Actualizar README, CHANGELOG y este PLAN.

## Verificación

- [x] OpenAPI 1.9.0 válido con `kin-openapi`.
- [x] `go test ./...`.
- [x] `make check`.

---

# Plan — hnmd 1.8.0 (módulo shopping)

Estado: contrato 1.8.0 publicado en `openapi.yaml` (2026-11-28); implementación completada y verificada con tests automáticos. La representación Markdown y `/shopping/top` se retiraron en 1.9.0. Los planes 1.7.0, 1.6.0 y 1.5.0 se conservan más abajo como histórico.

## Objetivo

Añadir un módulo hermano de `/todos` para listas de compras futuras, con la misma semántica de transporte (ETag, paginación, `If-Match`, `X-Request-ID`, CORS, gzip) pero con modelo propio: cantidades, unidades, precios, totales, fecha de necesidad y estado `purchased`. Sin cambios que rompan los clientes 1.7.

## Decisiones

- Store file-based separado (`SHOPPING_FILE`, default `<data_dir>/shopping.json`), sin tocar `todos.json`. Límite `SHOPPING_MAX_ITEMS=1000`.
- Reutilizar validación de `internal/todo` donde encaja: `ValidTag`, `NormalizeTags`, `ParseText` (hashtags), `NormalizeDueDate` y el patrón de tag `^[a-z0-9][a-z0-9_-]{0,31}$`.
- Taxonomía única: hasta 10 tags, el primero es el pasillo y agrupa el Markdown. No se añaden `category` ni `store` como campos.
- `quantity` numérico (0.001–9999, 3 decimales, default 1) y `unit` libre en minúsculas. `price_minor` entero en la unidad mínima de la moneda; `SHOPPING_CURRENCY` (default `EUR`) es única por servidor y se expone como campo de solo lectura en cada ítem.
- `totals` globales calculados en servidor: `open_minor`, `purchased_minor`, `total_minor` y `unpriced_open` para no ocultar los ítems sin precio.
- `purchased` booleano + `purchased_at` en lugar de `done`/`done_at`. `due_date`, `due_days`, `tz`, `overdue` y `due_soon` mantienen la semántica de tareas.
- Orden: pendientes por tag primario, luego `due_date` ascendente (sin fecha al final) y `title`/`created_at`; comprados al final por `purchased_at` descendente. Así una sección de pasillo no se fragmenta.
- Escrituras individuales (`POST` idempotente, `PATCH`, `DELETE`) con `If-Match` obligatorio en `PATCH`/`DELETE` y `ETag` = `revision`, igual que tareas.
- Operaciones masivas como excepción documentada: idempotentes, sin `If-Match`. Alta atómica de ≤100 ítems; marcado de ≤200 como comprados; vaciado de comprados con `before` opcional. Cada cambio incrementa `revision`.
- `GET /shopping/top` reutiliza `store.IndexItem` y `HnIndexResponse` con `type: shopping`, `id: shopping` / `shopping-tag-<tag>`.
- `generated_at` = `store.LastModified()`; ETag débil calculado sobre el cuerpo final tras paginar y truncar. `no-store` en ítems y Markdown; `private, no-cache` en `/shopping` y `/shopping/tags`.
- `/status` expone `shopping_item_count` como campo opcional en 1.8.0 para no invalidar respuestas de servidores 1.7; pasa a `required` en la fase S5, cuando la implementación lo emita siempre.
- Auth igual que tareas: bearer cuando `API_KEYS` está configurado; con auth deshabilitada, `403` salvo `SHOPPING_ALLOW_INSECURE_WRITES=true`. `SHOPPING_TIMEZONE` con fallback a `TODO_TIMEZONE`/`UTC`.

## Fases

### S0 — Contrato

- [x] `openapi.yaml` 1.8.0: paths `/shopping*`, parámetros, respuestas, schemas, `ErrorResponse.shopping_item_id`, descripción del módulo y encabezados de `/top`.
- [x] `doc.Validate` y `TestResponsesMatchOpenAPIContract` pasan con el contrato nuevo (rutas antiguas sin cambios de comportamiento).

### S1 — Dominio `internal/shopping`

- [x] `Item` con `id`, `title`, `tags`, `details`, `due_date`, `quantity`, `unit`, `price_minor`, `currency`, `purchased`, `created_at`, `updated_at`, `purchased_at`, `revision`.
- [x] `Store` file-based con escritura atómica, `LastModified()` monótono, `NewID()`, clone defensivo y límite de 1000 ítems.
- [x] Normalización: hashtags vía `todo.ParseText`, tags vía `todo.NormalizeTags`, `due_date` vía `todo.NormalizeDueDate`, `quantity` (3 decimales), `unit` y `price_minor`. Errores de validación con `Field` para `400`.
- [x] `FilterItems` / `SortItems` / `ComputeCounts` / `ComputeTagCounts` / `ComputeTotals` con el orden y los contadores definidos; `untagged` incluido.
- [x] Tests unitarios de normalización, límites, idempotencia por ID, revisiones, filtros, conteos y totales.

### S2 — Config y wiring

- [x] `internal/config`: `SHOPPING_FILE`, `SHOPPING_MAX_ITEMS`, `SHOPPING_CURRENCY`, `SHOPPING_TIMEZONE`, `SHOPPING_ALLOW_INSECURE_WRITES`.
- [x] `RouterDeps.Shopping` y creación del handler con `publicBaseURL`, location y `writesAllowed`.
- [x] Registrar en `api.NewRouter` todas las rutas del contrato; `/v1/shopping/items/bulk` antes que `/v1/shopping/items/{id}`.
- [x] `/status` añade `shopping_item_count`.

### S3 — Handler HTTP

- [x] `internal/api/shopping_handler.go`, `shopping_read.go`, `shopping_write.go`, `shopping_params.go`, `shopping_response.go`, espejo de los archivos `todo_*`.
- [x] `GET /shopping` y `/shopping/tags`: paginación, filtros, `generated_at` estable, `ETag` débil y `304`.
- [x] `GET/HEAD /shopping.md`, `GET/HEAD /shopping/tags/{tag}.md`: `Content-Length`, `Content-Disposition`, `no-store` y truncado a 512 KiB.
- [x] `GET /shopping/top`: mismo indexador que `/todos/top` con `type: shopping`.
- [x] CRUD individual: `200`/`201` idempotente, `404`, `412` con `current_revision`, `428`, `403`, `413`.
- [x] Masivas: alta atómica, marcado por IDs y vaciado de comprados, con los objetos de respuesta del contrato.
- [x] Errores con `ErrorResponse` (incluye `shopping_item_id`) y `Vary`/gzip heredados del middleware.

### S4 — Markdown

- [x] `internal/shopping/render.go`: `# Compra`, cabecera con pendientes/comprados/total/~sin precio/fecha, secciones `## #<tag>` y `## Sin etiqueta`, `## Comprados` solo con `status != open`.
- [x] Línea `- [ ] 2 kg Patatas #urgente — 2,40 € (vence YYYY-MM-DD)` con `details` indentado; vista por tag plana y sin repetir el tag filtrado.
- [x] Tests de render: vacío, sin tags, comprados, formato de precios, truncado y filtro por tag.

### S5 — Tests de contrato y regresión

- [x] Extender `internal/api/contract_test.go` con casos shopping: crear/recrear, `400`, `403`, `412`, `428`, índices, Markdown, HEAD, top, bulk y clear.
- [x] `shopping_cache_test.go`: ETag estable y `304`, cambio tras escritura, `private, no-cache` en índices y `no-store` en mutables.
- [x] `shopping_limits_test.go`: 100/200 IDs, 64 KiB de body, 1000 ítems, fechas y timezone inválidas.
- [x] Pasar `shopping_item_count` a `required` en `StatusResponse` y verificar que el contrato sigue verde.
- [x] Regresión: todos los tests de `/todos`, `/top` y artículos siguen pasando.

### S6 — Documentación

- [x] `README.md`: variables nuevas, ejemplos `curl` (alta, bulk, checkout, revalidación) y flujo KindleHome vía `/shopping/top`.
- [x] `CHANGELOG.md`: entrada 1.8.0 con notas para clientes (campos nuevos, `purchased`, `totals`, endpoints masivos).
- [x] Este `PLAN.md` actualizado al cerrar cada fase.

### S7 — Verificación y entrega

- [x] `make check` (gofmt, vet, golangci-lint, `go test -race`, govulncheck).
- [x] Matriz manual `curl`: auth, paginación, `If-None-Match`/304, gzip, `If-Match`/412/428, idempotencia, bulk, clear y `HEAD`.
- [x] Build de la imagen Docker y arranque con `shopping.json` persistente.

## Fuera de alcance

- Recurrencia/restock (`repeat_every_days`) y compra parcial (`purchased_quantity`).
- `store`/`category` como campos propios, URL/barcode/SKU, sustitutos, plantillas de compra y presupuesto mensual.
- Alertas de precio (requieren scraping), multi-moneda por ítem, listas compartidas y permisos por usuario.
- Enlace `source_task_id` con `/todos`: se haría en una iteración separada para evitar acoplamiento entre stores.
- Cambiar `ErrTaskLimit` a `409`/`422` y endpoint `/metrics` (pendientes de 2.0).

## Verificación

- [x] Contrato 1.8.0 cargado por `kin-openapi` (`doc.Validate`) y `TestResponsesMatchOpenAPIContract` en verde (2026-11-28).
- [x] S1 — Dominio y tests unitarios.
- [x] S2 — Config y wiring.
- [x] S3 — Handler HTTP.
- [x] S4 — Markdown.
- [x] S5 — Contrato ampliado y regresión.
- [x] S6 — Documentación.
- [x] S7 — `make check`, matriz `curl` e imagen Docker.

## Criterios de aceptación

- Las 9 rutas `/shopping*` del contrato responden según el esquema 1.8.0 con bearer, y las antiguas no cambian.
- Dos lecturas idénticas de `/shopping` y `/shopping/tags` devuelven el mismo ETag; `If-None-Match` → `304` sin cuerpo, y cambia tras cualquier escritura.
- `PATCH`/`DELETE` sin `If-Match` → `428`; con revisión obsoleta → `412` y `current_revision`. Las masivas son idempotentes y no incrementan `revision` en `unchanged`.
- `totals` y `counts` son globales; `items` y `tags` son la página filtrada; `unpriced_open` coincide con el número de pendientes sin precio.
- El Markdown agrupa por tag primario, muestra cantidades y precios y es re-descargable en cada refresco; `HEAD` devuelve `Content-Length` sin cuerpo.
- `go test ./...`, `go test -race ./...`, `go vet ./...`, `go build ./...` y `make check` pasan.

---

# Plan — hnmd 1.7.0

Estado: 1.7.0 completado, verificado y publicado (2026-11-27). Los planes 1.6.0 y 1.5.0 se conservan más abajo como histórico.

## Objetivo

Endurecer el backend 1.6.0 sin cambiar el contrato salvo donde estaba roto: bugs de contrato y robustez, seguridad, observabilidad, mantenibilidad y tooling.

## Fases

- [x] F1 — Bugs: ETag de tareas igual a la revisión; duraciones validadas (> 0); el apagado cancela el refresh en curso.
- [x] F2 — Seguridad: guard anti-SSRF en el scraper (IP resuelta al conectar, http/https, ≤ 5 redirects, sin proxy); `content_error` con códigos estables; `User-Agent` en el cliente HN; `Retry-After` de 15 s.
- [x] F3 — Observabilidad: `slog` JSON, access log, `X-Request-ID`, recover, `last_refresh_error` en `/v1/status`.
- [x] F4 — Mantenibilidad: `internal/config`, `api.NewRouter`, `run`/`serve` testeables, `todo.go` dividido, `marshalWithin`, `todo.ValidTag`, un reloj por request, gzip con pool y umbral, `HEAD /v1/top`.
- [x] F5 — Tooling: `.golangci.yml`, Makefile, CI, test de contrato OpenAPI, healthcheck de Docker, `nosniff`, Go 1.27.4 y `x/net`/`x/text` parcheados.

## Fuera de alcance

- `ErrTaskLimit` sigue respondiendo `400`; cambiarlo a `409`/`422` rompe el contrato (candidato a 2.0).
- Endpoint `/metrics`.

## Verificación

- [x] `make check` (gofmt, vet, golangci-lint, `go test -race`, govulncheck) en local.
- [x] CI verde en GitHub Actions.
- [x] Servidor real: 20/20 artículos capturados con el guard activo, logs JSON, `X-Request-ID`, apagado limpio.
- [x] Imagen Docker: `HEALTHCHECK` en `healthy`, versión embebida.

---

# Plan — hnmd 1.6.0

Estado: backend 1.6.0 completado y verificado (2026-11-27).

## Objetivo

Cerrar los huecos de revalidación y de acceso desde clientes web/Android sobre el backend 1.5.0, sin romper el contrato existente: ETags estables en los índices de tareas, CORS con allowlist y documentación actualizada.

## Decisiones

- `generated_at` de `/v1/todos` y `/v1/todos/tags` fijado a `store.LastModified()`; fallback al arranque del handler cuando el store está vacío.
- ETag débil calculado sobre el cuerpo final; `If-None-Match` → `304` con `ETag`, `Last-Modified` y sin cuerpo.
- `Cache-Control: private, no-cache` en los dos índices JSON; `no-store` en tareas, Markdown, `/v1/status` y errores. `/v1/todos/top` se deja fuera de alcance.
- CORS con `CORS_ORIGINS` (default `web`, `http://localhost:5173`, `https://localhost`, `capacitor://localhost`), reemplazando los defaults cuando la variable está definida. `*` se ignora.
- `OPTIONS` → `204` antes de auth; se permiten `Authorization`, `Content-Type`, `If-Match`, `If-None-Match`; se exponen `ETag`, `Retry-After`, `Location`; `Vary: Origin`.
- Orden de middleware: `GzipMiddleware(CORS(mux))`, con auth aplicada por ruta dentro del mux.

## Fases

### C0 — Baseline

- [x] Verificación base de herramientas y tests al cierre de la iteración (`gofmt`, `go vet`, `go test`).

### C1 — ETag y caché

- [x] `internal/api/todo.go`: timestamp de fallback estable en `TodoHandler`.
- [x] Helpers `indexModified` / `indexGeneratedAt` y writer `writeTodoIndexJSON`.
- [x] `Index` y `Tags` usan `generated_at` estable, `Last-Modified` y revalidación.
- [x] El ETag se calcula después del truncado y varía con paginación y filtros.
- [x] `writeTodoJSON` mantiene `no-store` para tareas y errores.

### C2 — CORS

- [x] `internal/api/cors.go` con allowlist, preflight `204`, headers permitidos/expuestos y `Vary: Origin`.
- [x] `parseCORSOrigins` en `cmd/server/main.go` con defaults, limpieza y deduplicación.

### C3 — Wiring

- [x] Mux envuelto con `api.GzipMiddleware(api.CORS(corsOrigins)(mux))`.
- [x] Rutas auditadas: todas las del contrato siguen registradas con la misma auth y gzip.

### C4 — Tests

- [x] `internal/api/todo_cache_test.go`: ETag estable y 304 en `/v1/todos` y `/v1/todos/tags`, cambio tras escritura, paginación y `no-store` en mutables.
- [x] `internal/api/cors_test.go`: preflight permitido/denegado, sin auth, headers, `Vary` y convivencia con gzip.
- [x] `cmd/server/main_test.go`: `parseCORSOrigins`.
- [x] Tests preexistentes de paginación, idempotencia, `412`, `304` y gzip siguen pasando.

### C5 — Documentación

- [x] `openapi.yaml` 1.6.0: CORS, 304 en índices, `Last-Modified`, `Cache-Control` y descripción de `generated_at`.
- [x] `README.md`: configuración, sección CORS, revalidación de índices y cambios 1.6.0.
- [x] `CHANGELOG.md`: entrada 1.6.0 y notas de migración.
- [x] Este `PLAN.md`.

### C6 — Verificación

- [x] `gofmt -l .`
- [x] `go vet ./...`
- [x] `go test ./...`
- [x] `go test -race ./...`
- [x] `go build ./...`
- [ ] Matriz manual `curl` completa de preflight CORS, 304, gzip, paginación, idempotencia y `412` contra un servidor en ejecución. Ya verificados: preflight CORS y `304` en `/v1/todos`.

## Criterios de aceptación

- Dos lecturas idénticas de `/v1/todos` y `/v1/todos/tags` devuelven el mismo ETag; `If-None-Match` devuelve `304` sin cuerpo.
- El ETag cambia cuando cambian las tareas, el filtro o la página.
- Los índices usan `private, no-cache`; tareas, Markdown, status y errores mantienen `no-store`.
- `OPTIONS` responde `204` sin API key y solo los orígenes permitidos reciben `Access-Control-Allow-Origin`.
- Se exponen `ETag`, `Retry-After` y `Location`, se permiten los cuatro headers requeridos y las respuestas llevan `Vary: Origin`.
- `go test ./...`, `go test -race ./...`, `go vet ./...` y `go build ./...` pasan.

---

# Plan — hnmd 1.5.0

Estado: backend 1.5.0 completado y verificado (2026-11-24).

## Objetivo

Cerrar los huecos de contrato y robustez del backend antes de construir el cliente
Android. El alcance acordado es P0 + P1, con cambios breaking documentados en
`CHANGELOG.md`.

## Decisiones

- Errores JSON unificados en todos los endpoints.
- `/v1/status` dentro de `/v1` y protegido por bearer cuando `API_KEYS` está activo.
- `tz` por petición y `TODO_TIMEZONE` como fallback; default `UTC`.
- Gzip con `Vary: Accept-Encoding`; ETag débil en top y artículos.
- 304 mediante `If-None-Match` para `/v1/top` y `/v1/articles/{itemId}.md`.
- Paginación `limit`/`offset`:
  - `/v1/top`: límite 20, máximo 30.
  - `/v1/todos` y `/v1/todos/tags`: límite 100, máximo 500.
- Creación idempotente con `id` opcional: si existe, `200`; si es nueva, `201`.
- `If-Match` obligatorio en `PATCH` y `DELETE` de tareas; `428` si falta y `412`
  si la revisión no coincide. `If-Match: *` fuerza la escritura.
- `LastModified` de tareas basado en un timestamp de store monótono.

## Fases

### B0 — Baseline

- [x] `go test ./...` en `0b06280`: todo pasa.
- [x] `gofmt -l .`: sin salida.
- [x] `go vet ./...`
- [x] `go test -race ./...`
- [x] `go build ./...`

### B1 — P0

- [x] Unificar errores y corregir `method_not_allowed`.
- [x] Añadir `/v1/status`.
- [x] Añadir `tz`/`TODO_TIMEZONE`.
- [x] Añadir middleware gzip.
- [x] Implementar 304 con ETag débil en top y artículos.

### B2 — P1

- [x] Paginación `limit`/`offset` en top, todos y tags.
- [x] Creación idempotente.
- [x] `If-Match` obligatorio y conflicto de revisión.
- [x] Timestamp de store monótono.

### B3 — Documentación

- [x] `openapi.yaml` 1.5.0.
- [x] `README.md`.
- [x] `CHANGELOG.md`.
- [x] Este `PLAN.md`.

### B4 — Verificación

- [x] `gofmt -l .`
- [x] `go vet ./...`
- [x] `go test ./...`
- [x] `go test -race ./...`
- [x] `go build ./...`
- [ ] Matriz `curl` de status, 304, gzip, paginación, idempotencia, `If-Match` y timezone.

### B5 — Handoff Android

- [x] Congelar contrato 1.5.0 en `openapi.yaml`, `README.md` y `CHANGELOG.md`.
- [x] Documentar flujos Android: 304, `If-Match`, `tz` y paginación en la sección
      `Migration for clients` de `CHANGELOG.md`.

## Criterios de aceptación

- No hay respuestas de error con formatos distintos.
- Un cliente puede revalidar top/artículos con `If-None-Match` y recibir 304.
- Gzip funciona sin romper ETag, `Content-Length` ni `Vary`.
- Las escrituras sin `If-Match` reciben 428; las obsoletas reciben 412 con la
  revisión actual.
- `LastModified` no retrocede al borrar la última tarea.
- `go test ./...`, `go test -race ./...`, `go vet ./...` y `go build ./...` pasan.

# Plan — hnmd 2.0.0: subtareas de un nivel y orden manual

Estado: implementado y verificado (2026-11-30). Las comprobaciones de `gofmt`, `go vet`, `golangci-lint`, `go test` y `go test -race` pasan.

> Nota de versionado: este plan consume el major 2.0.0. La retirada de
> `API_KEYS`/`PROTECT_HEALTH` del plan de auth se reprograma a 3.0.0 para no
> reutilizar el mismo número de contrato.

## Objetivo

Permitir que una tarea raíz agrupe subtareas y que ambos niveles tengan un
orden manual persistente, sin introducir dependencias bloqueantes ni árboles
profundos. El cambio de contrato es breaking y se publica como 2.0.0.

## Decisiones

- **Un solo nivel:** una raíz (`parent_id: null`) puede tener subtareas; una
  subtarea no puede tener hijos ni convertirse en padre.
- **Orden manual:** `position` entero por grupo de hermanos. `sort=position` es
  el orden por defecto de la API; `sort=due` conserva el orden anterior.
- **Estado independiente:** `done` no se propaga. Cada raíz expone
  `children_total`, `children_open` y `children_done` como progreso derivado.
- **Borrado seguro:** borrar una tarea con hijos devuelve `409 has_children`;
  el cliente debe borrar los hijos primero. No hay cascada.
- **Sin herencia de tags:** una subtarea tiene sus propios tags; la vista
  completa agrupa solo raíces por tag primario.
- **Filtros como bosque:** un nodo cuyo padre no está en la respuesta se
  considera raíz en esa vista. Los clientes que quieran el árbol completo
  piden `status=all`.
- **Límites:** máximo 100 hijos por raíz; `TODO_MAX_TASKS` sigue siendo global
  e incluye subtareas.
- **Contrato:** OpenAPI 2.0.0; `schema_version: 2` en `/todos` y
  `/todos/tags`; store `schema_version: 2`.

## Modelo

`TodoTask` añade:

| Campo | Tipo | Persistido | Descripción |
| --- | --- | --- | --- |
| `parent_id` | string/null | sí | Raíz si es `null`; ID de la raíz padre si es subtarea. |
| `position` | integer | sí | Orden entre hermanos, base 0. |
| `children_total` | integer | no | Total de subtareas. |
| `children_open` | integer | no | Subtareas abiertas. |
| `children_done` | integer | no | Subtareas hechas. |

Invariantes del store:

- el padre existe y es raíz;
- una tarea con hijos no puede tener `parent_id`;
- no hay ciclos ni duplicados de ID;
- las posiciones se normalizan al cargar y tras cada escritura;
- un fichero v1 se migra a v2 asignando posiciones según el orden legacy.

## API

- `POST /v1/todos/tasks` acepta `parent_id` opcional. La creación idempotente
  con `id` existente no mueve la tarea.
- `POST /v1/todos/tasks/{id}/move` con
  `{"parent_id": <string|null>, "position": <integer>}`. Requiere `If-Match`.
  `position` es el índice final entre los hermanos; si excede, se normaliza al
  final.
- `PATCH /v1/todos/tasks/{id}` sigue editando solo campos de la tarea; no
  acepta `parent_id` ni `position`.
- `DELETE /v1/todos/tasks/{id}` devuelve `409 has_children` si tiene hijos.
- `GET /v1/todos` y `GET /v1/todos/tasks/{id}` devuelven los campos nuevos.
- `items` sigue plano, en pre-order, con `parent_id` y `position`; el cliente
  construye el árbol.

## Fases

### T1 — Dominio y store

- [x] `Task`: `ParentID`, `Position`; `CloneTask` clona el padre.
- [x] `TaskView` + `BuildViewMap` con el progreso derivado.
- [x] `MaxChildren`, `ErrChildLimit`, `ErrHasChildren`.
- [x] Store `schema_version: 2`, carga v1/v2, migración y validación de
      padres/ciclos/límites.
- [x] `Create`/`CreateWithID` validan y asignan posición al final.
- [x] `MoveIfRevision` con validación de padre, límite y renumeración.
- [x] `DeleteIfRevision` rechaza padres con hijos.
- [x] Renumeración determinista y rollback ante fallo de guardado.

### T2 — Render Markdown

- [x] Construcción de bosque y orden por `position` o `due`.
- [x] Render anidado a 2 espacios por nivel; detalles en la columna de
      contenido.
- [x] Vista completa agrupa raíces; vista por tag es un bosque estricto.
- [x] Truncado seguro sobre pre-order.
- [x] `SortTasks` legacy se conserva para `sort=due` y tests.

### T3 — API

- [x] `parseTodoFilter` con `sort` validado (`position` por defecto).
- [x] `CreateTask` con `parent_id`, errores de padre/límite y respuesta con
      progreso.
- [x] `MoveTask` (`POST /tasks/{id}/move`) con `If-Match`, `428`, `412`, `400`.
- [x] `DeleteTask` mapea `ErrHasChildren` a `409`.
- [x] `Index`, `Tags`, `GetTask` y respuestas de escritura usan `TaskView`.
- [x] `schema_version: 2` en los índices de todos.
- [x] Router: nueva ruta y `Allow` correcto.

### T4 — Contrato

- [x] `TodoTask` con los cinco campos nuevos.
- [x] `CreateTodoRequest.parent_id`.
- [x] `MoveTodoTaskRequest` y path `/todos/tasks/{id}/move`.
- [x] `TodoIndexResponse.filter.sort` y `schema_version: 2`.
- [x] Respuesta `409 HasChildren` y ejemplo en `ErrorResponse`.
- [x] Ejemplos y descripciones de Markdown anidado.

### T5 — Tests

- [x] Store: migración v1→v2, validación de padres, ciclos, límite de hijos,
      `MoveIfRevision`, borrado con hijos, rollback.
- [x] Render: árbol, detalles indentados, filtros como bosque, truncado.
- [x] API: crear subtarea, mover, reordenar, `409`, progreso, `sort=due`.
- [x] Contrato: validar las nuevas rutas y respuestas con kin-openapi.
- [x] Actualizar los tests existentes que esperan `schema_version: 1`, orden
      legacy o la vista de tag plana.

### T6 — Documentación

- [x] `README.md`: tabla de endpoints, modelo, orden, progreso, borrado,
      migración y límites.
- [x] `CHANGELOG.md`: sección breaking 2.0.0.
- [x] `openapi.yaml` 2.0.0.
- [x] Este `PLAN.md`.

### T7 — Verificación

- [x] `gofmt -l .`
- [x] `go vet ./...`
- [x] `go test ./...`
- [x] `go test -race ./...`
- [x] `go build ./...`
- [x] Matriz `curl`: crear raíz, crear subtarea, mover, reordenar, `409`,
      `sort=due`, Markdown anidado y 304.

## Criterios de aceptación

- Una raíz puede tener hasta 100 subtareas y ambas se ordenan manualmente.
- Una subtarea no puede tener hijos ni adoptar el rol de padre.
- Marcar una raíz como hecha no modifica a sus hijos y el progreso sigue
  visible.
- Borrar una raíz con hijos devuelve `409`; borrar los hijos primero permite
  borrar la raíz.
- El JSON y el Markdown respetan el orden manual y reconstruyen el bosque.
- Un fichero v1 se abre sin pérdida de tareas y se guarda como v2.
- `go test ./...`, `go test -race ./...`, `go vet ./...` y `go build ./...`
  pasan.
