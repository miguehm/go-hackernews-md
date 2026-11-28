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
