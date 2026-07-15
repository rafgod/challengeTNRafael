# Numerator ID Generation

## Objetivo
Obtener IDs únicos para transactions y receivables desde el Numerator Service, con dos estrategias concurrent-safe desarrolladas en paralelo, y conversión a `string` para json-server.

## Out of scope
- UUID, snowflake u otros generadores locales
- Reimplementar el Numerator
- Usar `PUT /numerator` sin verificación (sobrescribe sin control de carrera)
- Exponer endpoints propios que reimplementen el Numerator hacia el exterior

## Diseño
- Puerto outbound: `IDGenerator` en `internal/application/ports/outbound` con **ambos** métodos:
  - `NextID(ctx)` → estrategia CAS (`test-and-set`)
  - `NextIDWithLock(ctx)` / `GetWithLock(ctx)` → estrategia exclusividad (`lock` + `unlock`)
- Adapter HTTP hacia `http://localhost:3000`
- Timeouts + `context.Context` en todas las llamadas
- Capas: usecase pide ID vía port; no conoce URLs ni JSON del Numerator
- Patrón de referencia: adapters HTTP outbound tipados (interfaces en ports)
- Selección de estrategia: configurable (p.ej. env `NUMERATOR_STRATEGY=cas|lock`); default recomendado `cas`. Ambas implementaciones deben convivir y testeable en paralelo

### Estrategia A — `NextID` (optimistic CAS)
1. `GET /numerator` → `current`
2. `PUT /numerator/test-and-set` `{ "oldValue": current, "newValue": current+1 }`
3. Si `400` con `currentNumerator` → reintentar con el valor actualizado (backoff acotado)
4. Devolver `strconv.FormatInt(assigned, 10)`

### Estrategia B — `NextIDWithLock` / `GetWithLock` (exclusivity)
Objetivo: evitar race condition serializando la lectura/asignación del numerator mediante el lock remoto.

Flujo:
1. `POST /numerator/lock` `{ "timeout": <ms> }` → adquirir exclusividad (default timeout cliente: 10_000 ms, alineado al servicio)
2. `GET /numerator` → `current` (solo bajo lock)
3. Reservar ID: `PUT /numerator` `{ "value": current+1 }` **o** `test-and-set` mientras se sostiene el lock (equivalente bajo exclusividad)
4. `DELETE /numerator/lock` → **siempre** liberar (también en paths de error; preferir `defer`/cleanup garantizado)
5. Devolver el ID asignado (`current`) como string

Reglas de contingencia (obligatorias):
- El lock **no** se libera solo: todo `return`/`error`/`panic` recuperable debe ejecutar unlock
- Si `POST /lock` responde `400` (timeout sin adquirir) → no leer/incrementar; retornar `ErrIDLockNotAcquired` (reintento externo opcional y acotado)
- Si se adquirió el lock y falla GET/PUT → ejecutar unlock y propagar `ErrIDGenerationFailed` / timeout
- Si se obtuvo el ID pero falla unlock → reintentar unlock N veces (backoff); si sigue fallando: retornar el ID **y** señalizar `ErrIDLockReleaseFailed` (o log + métrica) para no descartar un ID ya reservado, dejando documentado el riesgo de lock stuck
- Cancelación de `ctx` tras haber adquirido el lock → unlock best-effort antes de salir
- Nunca dejar el flujo sin intento de unlock si el lock fue adquirido en esta llamada

## Tareas (desarrollo paralelo)

| ID | Tarea | Entrega | Dependencias |
|---|---|---|---|
| N1 | Port `IDGenerator` con `NextID` y `NextIDWithLock` | Interface + fakes para tests | — |
| N2 | Adapter CAS (`NextID`) | Cliente HTTP `GET` + `test-and-set` + retries | N1 |
| N3 | Adapter Lock (`NextIDWithLock` / `GetWithLock`) | Cliente HTTP `lock` → get/inc → `unlock` + cleanup | N1 |
| N4 | Tests concurrencia CAS | 2+ goroutines, sin IDs duplicados | N2 |
| N5 | Tests concurrencia Lock | 2+ goroutines, sin IDs duplicados + unlock siempre | N3 |
| N6 | Tests error/contingencia Lock | lock timeout, unlock en fallo parcial, ctx cancel, unlock retry | N3 |
| N7 | Wiring / feature flag de estrategia | `NUMERATOR_STRATEGY=cas\|lock` en DI | N2, N3 |

> N2 y N3 se desarrollan **en paralelo** sobre el mismo port (N1). El use case de create-transaction consume una sola implementación según configuración.

## Contratos HTTP (servicio externo — Numerator `:3000`)

### `GET /numerator`
**Response `200`**
```json
{ "value": 1 }
```
> Shape exacta del body: TBD al inspeccionar el servicio en runtime; el puerto outbound debe adaptar al JSON real.

### `PUT /numerator/test-and-set`
**Request**
```json
{ "oldValue": 1, "newValue": 2 }
```

**Response éxito**
```json
{ "value": 2 }
```
> Shape exacta: TBD al inspeccionar; semántica: retorna el nuevo valor.

**Errores**
| Condición | Status | Body |
|---|---|---|
| CAS fallido (valor cambió) | `400` | `{ "error": "Numerator does not match the expected old value.", "currentNumerator": <number> }` |
| Timeout / red | — | error de transporte → retry o fallar el caso de uso |

### `POST /numerator/lock` (estrategia `GetWithLock`)
**Request**
```json
{ "timeout": 10000 }
```
`timeout` en milisegundos (default del servicio: 10_000).

**Response éxito `200`**
> Body: TBD en runtime; semántica: lock adquirido. Solo una solicitud puede mantener el lock a la vez.

**Errores**
| Condición | Status | Body / acción |
|---|---|---|
| No se obtiene el lock antes del timeout | `400` | No continuar; `ErrIDLockNotAcquired` |
| Timeout / red del cliente | — | No asumir lock; no llamar unlock “a ciegas” si no se confirmó acquire |
| Lock ya tomado por otro | espera hasta `timeout` o `400` | Retry acotado solo si la política del caller lo permite |

### `DELETE /numerator/lock` (estrategia `GetWithLock`)
Libera el lock (`lock = false`). Si ya estaba libre, permanece sin cambios.

**Errores / contingencia**
| Condición | Acción |
|---|---|
| Unlock falla (5xx / red) | Reintentar N veces; si persiste → `ErrIDLockReleaseFailed` + alerta (riesgo de lock stuck) |
| Unlock tras error en GET/PUT | Obligatorio (cleanup); el error original se preserva / se wrappea |
| Doble unlock | Seguro (idempotente a nivel servicio) |

### `PUT /numerator`
Usable **solo** bajo lock adquirido por esta misma llamada (incremento `current+1`). No usar sin lock ni como estrategia CAS.

## Errores de dominio
| Error | Cuándo |
|---|---|
| `ErrIDGenerationFailed` | agotados reintentos CAS / fallo get-or-increment bajo lock / Numerator inaccesible |
| `ErrIDGenerationTimeout` | contexto cancelado o deadline excedido |
| `ErrIDLockNotAcquired` | `POST /numerator/lock` no adquirió antes del timeout (`400`) |
| `ErrIDLockReleaseFailed` | ID pudo asignarse (o no) pero `DELETE /numerator/lock` falló tras retries — contingencia operativa |

## Requisitos funcionales (observabilidad)

Cada entrada pública (HTTP handler, RPC, job handler, exported function core) debe:

1. Emitir un log estructurado al finalizar con `duration_ms` (enteros) y `status`/`result`.
2. Emitir un log `ERROR` cuando ocurra un error (incluyendo stacktrace o `error_type`).
3. Propagar `correlation_id` en requests entre servicios.
4. Emitir métricas (histogram para latencias, counter para errores) con etiquetas `service` y `method`.

### Formato de logs (contract)

Formato JSON estructurado. Campos obligatorios:

| Campo | Tipo | Notas |
|---|---|---|
| `timestamp` | string | RFC3339 |
| `level` | string | `INFO`, `ERROR`, `DEBUG` |
| `service` | string | nombre del servicio |
| `environment` | string | `prod` / `staging` / `dev` |
| `method` | string | nombre lógico: `Package.Method` o ruta HTTP |
| `correlation_id` | string | propagado entre servicios |
| `duration_ms` | int | solo en logs de finalización |
| `status` | string | `success` / `fail` o HTTP status code |
| `error_message` | string | opcional, solo en `ERROR` |
| `error_stack` | string | opcional, solo en `ERROR` |

Ejemplo:

```json
{
  "timestamp": "2026-07-15T12:00:00Z",
  "level": "INFO",
  "service": "payments",
  "environment": "prod",
  "method": "Payments.Create",
  "correlation_id": "req-123",
  "duration_ms": 45,
  "status": "success"
}
```

## Documentación (`READMECHALLENGE.md`)

Al implementar o modificar esta feature, actualizar el archivo `READMECHALLENGE.md` en la raíz del proyecto (crear si no existe) con:

1. **Funcionalidad** de cada endpoint público nuevo o cambiado (propósito, request/response relevantes, errores principales).
2. **Diagrama de flujo** por endpoint (Mermaid `flowchart` o `sequenceDiagram`) que muestre el camino feliz y los puntos de error / compensación relevantes.
3. Mantener una sección por endpoint (o por operación pública equivalente: RPC, job, exported core) alineada al contrato de la spec.
4. No documentar endpoints de servicios externos reimplementados (json-server / Numerator); sí documentar cómo la API de orquestación los invoca dentro del flujo.

Plantilla sugerida por endpoint:

````markdown
### `METHOD /path`

Breve descripción de la funcionalidad.

**Flujo**

```mermaid
flowchart TD
  A[Request] --> B[Validar]
  B -->|ok| C[Caso de uso]
  C --> D[Response]
  B -->|error| E[4xx/5xx]
```
````

## Acceptance criteria

### Comunes
WHEN el Numerator está disponible y sin contención
THEN `NextID(ctx)` y `NextIDWithLock(ctx)` retornan un ID string no vacío derivado del valor numérico

WHEN dos goroutines solicitan IDs en paralelo (misma estrategia)
THEN obtienen IDs distintos (sin colisión)

WHEN el Numerator no responde a tiempo
THEN se propaga error tipado (no panic) y no se persiste transaction/receivable

### Estrategia CAS (`NextID`)
WHEN `test-and-set` responde 400 por CAS fallido
THEN el cliente reintenta con `currentNumerator` y eventualmente obtiene un ID o `ErrIDGenerationFailed`

### Estrategia Lock (`NextIDWithLock` / `GetWithLock`)
WHEN el lock se adquiere con éxito
THEN el flujo hace get/increment **solo** bajo lock y libera con `DELETE /numerator/lock` al terminar

WHEN `POST /numerator/lock` responde `400` (no adquirido a tiempo)
THEN no se lee ni incrementa el numerator y se retorna `ErrIDLockNotAcquired`

WHEN falla GET o PUT después de adquirir el lock
THEN se intenta `DELETE /numerator/lock` antes de retornar error (no dejar lock retenido por esta llamada)

WHEN el ID ya fue reservado pero falla el unlock tras retries
THEN se retorna el ID obtenido y se señaliza `ErrIDLockReleaseFailed` (o equivalente observable) para contingencia operativa

WHEN el `ctx` se cancela con el lock ya adquirido
THEN se ejecuta unlock best-effort y se propaga `ErrIDGenerationTimeout` / cancelación

WHEN dos callers compiten por el lock
THEN solo uno avanza a la vez; el otro espera hasta obtenerlo o falla con `ErrIDLockNotAcquired` sin generar ID duplicado
