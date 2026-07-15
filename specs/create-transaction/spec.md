# Create Merchant Transaction (orquestación)

## Objetivo

Endpoint de orquestación que crea una transacción de merchant, genera IDs con Numerator, enmascara la tarjeta, calcula comisión y persiste transaction + receivable en json-server de forma consistente.

## Out of scope

- Reimplementar CRUD de json-server
- Actualizar/eliminar transacciones desde la API de orquestación (salvo compensación interna)
- Auth, idempotency-key HTTP (puede agregarse después; no en v1)
- Float64 para dinero

## Diseño

- Capas: `domain` (Transaction, Receivable, fee rules) → ports → usecase `CreateTransaction` → adapters HTTP inbound + outbound
- Flujo usecase:
  1. Validar input (monto, method, tarjeta, fechas)
  2. Enmascarar `cardNumber` → últimos 4 dígitos
  3. `idTx = IDGenerator.NextID(ctx)`
  4. `POST {json-server}/transactions` con payload completo + `id`
  5. `idRx = IDGenerator.NextID(ctx)`
  6. Calcular receivable según reglas (ver tabla)
  7. `POST {json-server}/receivables`
  8. Si 7 falla → compensar `DELETE {json-server}/transactions/{idTx}` y retornar error
- Dinero: `shopspring/decimal` o equivalente; montos como string decimal en API
- `create_date` del receivable: RFC3339 (alineado al ejemplo del README); para debit = ahora; credit = ahora + 30 días usado como fecha de pago / referencia temporal
- Patrón de referencia hexagonal: `internal/application/usecase` + ports outbound `TransactionRepository`, `ReceivableRepository`, `IDGenerator`

### Reglas de receivable


| method        | status          | fecha de pago              | comisión (discount %) |
| ------------- | --------------- | -------------------------- | --------------------- |
| `debit_card`  | `paid`          | D+0 (misma fecha creación) | 2%                    |
| `credit_card` | `waiting_funds` | D+30                       | 4%                    |


Fórmulas (sobre `value` de la transaction):

- `subtotal` = value
- `discount` = value * fee% (como monto, string decimal)
- `total` = value - discount

Ejemplo README: value `100.00` + `credit_card` → discount `4.00`, total `96.00`, status `waiting_funds`.

## Contratos HTTP (API de orquestación — p.ej. `:8090`)

### `POST /transactions`

**Request**

```json
{
  "value": "100.00",
  "description": "Remera Negra M",
  "method": "credit_card",
  "cardNumber": "4111111111111111",
  "cardHolderName": "Simplenube Store",
  "cardExpirationDate": "04/28",
  "cardCvv": "222"
}
```

**Response `201 Created`**

```json
{
  "transaction": {
    "id": "4",
    "value": "100.00",
    "description": "Remera Negra M",
    "method": "credit_card",
    "cardNumber": "1111",
    "cardHolderName": "Simplenube Store",
    "cardExpirationDate": "04/28",
    "cardCvv": "222"
  },
  "receivable": {
    "id": "5",
    "transaction_id": "4",
    "status": "waiting_funds",
    "create_date": "2022-05-20T19:20:14.576-03:00",
    "subtotal": "100.00",
    "discount": "4.00",
    "total": "96.00"
  }
}
```

**Errores**


| Condición                                                                    | Status        | Body                                       |
| ---------------------------------------------------------------------------- | ------------- | ------------------------------------------ |
| JSON inválido                                                                | `400`         | `{ "error": "invalid json" }`              |
| Validación (`method` inválido, value ≤ 0, card vacía, expiry inválido MM/YY) | `400`         | `{ "error": "<mensaje>" }`                 |
| Fallo Numerator                                                              | `503`         | `{ "error": "id generation unavailable" }` |
| Fallo persistencia / consistencia                                            | `502` o `500` | `{ "error": "orchestration failed" }`      |


## Contratos HTTP (downstream json-server `:8080` — no reimplementar)

### `POST /transactions`

Usar body del README (incluir `id` string del Numerator; `cardNumber` ya enmascarado).

### `POST /receivables`

```json
{
  "id": "<string>",
  "transaction_id": "<string>",
  "status": "waiting_funds|paid",
  "create_date": "<RFC3339 o formato acordado>",
  "subtotal": "<decimal string>",
  "discount": "<decimal string>",
  "total": "<decimal string>"
}
```

### `DELETE /transactions/:id`

Solo compensación interna si falla el alta del receivable.

## Errores de dominio


| Error                     | Cuándo                                   |
| ------------------------- | ---------------------------------------- |
| `ErrInvalidAmount`        | value vacío, no numérico o ≤ 0           |
| `ErrInvalidPaymentMethod` | distinto de `debit_card` / `credit_card` |
| `ErrInvalidCard`          | número/holder/expiry/cvv inválidos       |
| `ErrInvalidExpiration`    | no formato MM/YY                         |
| `ErrOrchestrationFailed`  | fallo tras retries / compensación        |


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

WHEN se envía `POST /transactions` con datos válidos y `debit_card`
THEN se persisten transaction + receivable, status `paid`, fee 2%, IDs del Numerator, y `cardNumber` solo últimos 4

WHEN se envía `credit_card` con cualquier `value` válido
THEN receivable tiene `discount` = 4% del monto total (`value * 0.04`), `total` = `value - discount`, y `status` `waiting_funds`

WHEN `cardNumber` llega completo
THEN en storage y response solo figuran los últimos 4 dígitos

WHEN falla el POST del receivable
THEN se elimina la transaction creada (compensación) y el cliente recibe error (no queda huérfana)

WHEN `method` es inválido o `value` es `"0"`
THEN `400` y no se llama a json-server (o no quedan side-effects)