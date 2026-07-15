# Merchant Orchestration API (overview)

## Objetivo
API de orquestación en Go que procesa transacciones de un merchant, genera IDs vía Numerator, persiste en json-server y crea el receivable con comisión correcta — con consistencia y resiliencia bajo concurrencia.

## Out of scope
- Reimplementar endpoints de json-server (`:8080`) o del Numerator (`:3000`)
- UUID u otro generador de IDs distinto al Numerator
- Auth, rate limiting, multi-tenant, webhooks, liquidaciones batch
- Persistencia propia (DB local); json-server es la “DB” de desarrollo

## Diseño
- Stack: Go 1.22+, hexagonal (`domain` → `ports` → `usecase` → `adapters`)
- Servicios externos (docker compose del challenge):
  - json-server: `http://localhost:8080` (transactions + receivables)
  - Numerator: `http://localhost:3000`
- API propia (orquestación): puerto distinto, p.ej. `:8090` (evitar choque con json-server `:8080`)
- Dinero: strings decimales; cálculos con precisión decimal (evitar `float64`)
- Numerator: dos estrategias en paralelo (`specs/numerator-id-generation`): CAS (`test-and-set`) y `GetWithLock` (`POST/DELETE /numerator/lock`). Default recomendado: CAS; lock exige unlock garantizado (no auto-release)
- Consistencia create: si falla el receivable tras persistir la transaction → compensar (`DELETE /transactions/:id`) y devolver error

## Mapa de tareas (SDD)

| Orden | Spec | Entrega |
|---|---|---|
| 1 | [`../numerator-id-generation/spec.md`](../numerator-id-generation/spec.md) | Puerto + CAS (`NextID`) y Lock (`NextIDWithLock` / `GetWithLock`) en paralelo |
| 2 | [`../create-transaction/spec.md`](../create-transaction/spec.md) | `POST` orquestado: transaction + receivable + fees + mask tarjeta |
| 3 | [`../query-transactions/spec.md`](../query-transactions/spec.md) | Lecturas proxy/listado de transactions y receivables |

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

## Acceptance criteria (epic)

WHEN `docker compose up` está activo en el proyecto challenge
THEN la API de orquestación usa json-server y Numerator (no reimplementa esas APIs)

WHEN se crea una transacción válida
THEN existen transaction y receivable asociados, con IDs string provenientes del Numerator

WHEN hay requests concurrentes de creación
THEN no se generan IDs duplicados (estrategia Numerator con reintentos)

WHEN el método es `credit_card` con cualquier monto válido
THEN el receivable tiene `discount` = 4% del monto total (`value * 0.04`), `total` = `value - discount`, y `status` `waiting_funds`
