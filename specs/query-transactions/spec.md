# Query Transactions & Receivables

## Objetivo
Exponer lecturas en la API de orquestación para listar y obtener transactions/receivables ya persistidos en json-server (sin duplicar lógica de negocio de create).

## Out of scope
- DELETE/PUT públicos sobre transactions o receivables
- Filtros avanzados, paginación cursor, búsqueda full-text (v1: listado completo del json-server)
- Cache distribuida

## Diseño
- Use cases delgados: proxy/mapeo sobre ports outbound hacia json-server
- Capas: ports outbound `TransactionRepository.FindAll/FindByID`, `ReceivableRepository.FindAll/FindByID`
- Adapter HTTP client a `:8080`
- No regenerar IDs ni recalcular fees en lectura
- Patrón de referencia: mismo `Handler` hexagonal que create

## Contratos HTTP (API de orquestación)

### `GET /transactions`
**Response `200 OK`**
```json
[
  {
    "id": "1",
    "value": "100",
    "description": "T-Shirt Black/M",
    "method": "credit_card",
    "cardNumber": "3486",
    "cardHolderName": "Fonsi Julian",
    "cardExpirationDate": "04/28",
    "cardCvv": "290"
  }
]
```

### `GET /transactions/{id}`
**Response `200 OK`**: objeto transaction

**Errores**
| Condición | Status | Body |
|---|---|---|
| No existe | `404` | `{ "error": "transaction not found" }` |
| json-server caído | `502` / `503` | `{ "error": "persistence unavailable" }` |

### `GET /receivables`
**Response `200 OK`**: array de receivables

### `GET /receivables/{id}`
**Response `200 OK`**: objeto receivable

**Errores**
| Condición | Status | Body |
|---|---|---|
| No existe | `404` | `{ "error": "receivable not found" }` |

## Contratos HTTP (downstream — json-server)

| Endpoint | Método |
|---|---|
| `/transactions` | `GET` |
| `/transactions/:id` | `GET` |
| `/receivables` | `GET` |
| `/receivables/:id` | `GET` |

## Errores de dominio
| Error | Cuándo |
|---|---|
| `ErrTransactionNotFound` | ID inexistente |
| `ErrReceivableNotFound` | ID inexistente |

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

WHEN existen transactions en json-server
THEN `GET /transactions` las retorna sin alterar campos persistidos

WHEN se consulta un ID existente
THEN `GET /transactions/{id}` retorna `200` con el detalle

WHEN el ID no existe
THEN `404` con error tipado

WHEN json-server no está disponible
THEN error 5xx sin panic y sin inventar datos en memoria
