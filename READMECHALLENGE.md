# README Challenge — Orchestration API

Documentación funcional de operaciones públicas y flujos. Se actualiza con cada feature SDD.

## Cómo levantar la aplicación

Requisito: Go 1.22+.

Antes de arrancar la API de orquestación, deben estar disponibles los servicios externos:

- **Numerator** en `http://localhost:3000` (o el valor de `NUMERATOR_URL`)
- **json-server** en `http://localhost:8080` (o el valor de `JSON_SERVER_URL`)

Desde la raíz del repo:

```bash
go run ./cmd/api
```

Alternativa con Make:

```bash
make run
```

La API escucha en `:8090` por defecto. Variables de entorno opcionales:

| Variable | Default | Descripción |
|---|---|---|
| `PORT` | `8090` | Puerto HTTP de la API |
| `NUMERATOR_URL` | `http://localhost:3000` | Base URL del Numerator |
| `JSON_SERVER_URL` | `http://localhost:8080` | Base URL del json-server |
| `NUMERATOR_STRATEGY` | `cas` | Estrategia de IDs: `cas` o `lock` |

Ejemplo con puerto custom:

```bash
PORT=8090 go run ./cmd/api
```

Health check: `GET http://localhost:8090/health`

## Numerator ID Generation

Operaciones core exportadas vía puerto `IDGenerator` (no son endpoints HTTP de la API de orquestación). Invocan el Numerator externo (`NUMERATOR_URL`, default `http://localhost:3000`).

Configuración: `NUMERATOR_STRATEGY=cas|lock` (default `cas`).

### `Numerator.NextID` (estrategia CAS)

Obtiene un ID único con `GET /numerator` + `PUT /numerator/test-and-set` y reintentos ante conflicto. Propaga `X-Correlation-ID`. Emite log JSON de finalización y métricas (`service`, `method`).

**Errores principales:** `ErrIDGenerationFailed`, `ErrIDGenerationTimeout`.

**Flujo**

```mermaid
flowchart TD
  A[NextID ctx] --> B[GET /numerator]
  B --> C[PUT /numerator/test-and-set]
  C -->|200| D[Return ID string]
  C -->|400 CAS conflict| E[Retry con currentNumerator]
  E --> C
  C -->|agotados retries / red| F[ErrIDGenerationFailed / Timeout]
  B -->|error| F
```

### `Numerator.NextIDWithLock` (estrategia Lock / GetWithLock)

Serializa asignación con `POST /numerator/lock` → get/put → `DELETE /numerator/lock` (unlock siempre, también en error).

**Errores principales:** `ErrIDLockNotAcquired` (408/400 al lock), `ErrIDGenerationFailed`, `ErrIDLockReleaseFailed` (ID puede haberse reservado).

**Flujo**

```mermaid
flowchart TD
  A[NextIDWithLock ctx] --> B[POST /numerator/lock]
  B -->|408/400| C[ErrIDLockNotAcquired]
  B -->|ok| D[GET /numerator]
  D --> E[PUT /numerator value+1]
  E --> F[DELETE /numerator/lock]
  D -->|error| G[Unlock + ErrIDGenerationFailed]
  E -->|error| G
  F -->|ok| H[Return ID]
  F -->|falla tras retries| I[Return ID + ErrIDLockReleaseFailed]
```

## Create Transaction

API de orquestación (default `:8090`). Persiste en json-server (`JSON_SERVER_URL`, default `http://localhost:8080`) y genera IDs vía Numerator.

### `POST /transactions`

Crea transaction + receivable con fees (debit 2%/paid, credit 4%/waiting_funds), enmascara tarjeta a 4 dígitos y compensa con `DELETE /transactions/:id` si falla el receivable.

**Request:** `value`, `description`, `method`, `cardNumber`, `cardHolderName`, `cardExpirationDate`, `cardCvv`  
**Response `201`:** `{ transaction, receivable }`  
**Errores:** `400` validación, `503` Numerator, `502` orquestación/persistencia.

**Flujo**

```mermaid
flowchart TD
  A[POST /transactions] --> B[Validar input]
  B -->|error| C[400]
  B -->|ok| D[NextID transaction]
  D -->|fail| E[503]
  D --> F[POST json-server /transactions]
  F --> G[NextID receivable]
  G --> H[Calcular fee + receivable]
  H --> I[POST json-server /receivables]
  I -->|ok| J[201 Created]
  I -->|fail| K[DELETE transaction compensación]
  K --> L[502 orchestration failed]
```

## Query Transactions & Receivables

Lecturas proxy hacia json-server sin recalcular fees ni regenerar IDs.

### `GET /transactions`

Lista todas las transactions persistidas.

**Flujo**

```mermaid
flowchart TD
  A[GET /transactions] --> B[json-server GET /transactions]
  B -->|ok| C[200 array]
  B -->|caído| D[502 persistence unavailable]
```

### `GET /transactions/{id}`

Detalle de una transaction.

**Errores:** `404` not found · `502` persistence unavailable

**Flujo**

```mermaid
flowchart TD
  A[GET /transactions/id] --> B[json-server GET /transactions/id]
  B -->|ok| C[200 object]
  B -->|404| D[404 transaction not found]
  B -->|caído| E[502 persistence unavailable]
```

### `GET /receivables`

Lista todas las receivables persistidas.

**Flujo**

```mermaid
flowchart TD
  A[GET /receivables] --> B[json-server GET /receivables]
  B -->|ok| C[200 array]
  B -->|caído| D[502 persistence unavailable]
```

### `GET /receivables/{id}`

Detalle de una receivable.

**Errores:** `404` not found · `502` persistence unavailable

**Flujo**

```mermaid
flowchart TD
  A[GET /receivables/id] --> B[json-server GET /receivables/id]
  B -->|ok| C[200 object]
  B -->|404| D[404 receivable not found]
  B -->|caído| E[502 persistence unavailable]
```
