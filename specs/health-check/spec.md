# Health Check

## Objetivo
Exponer un endpoint HTTP que indique que la API está viva.

## Out of scope
- Checks de dependencias (DB, colas, etc.)
- Métricas o readiness/liveness separados
- Auth

## Diseño
- Handler en `internal/adapters/http`
- Puerto: env `PORT` o `:8080` por defecto (`cmd/api/main.go`)
- Patrón de referencia: `GET /health` en `handler.go`

## Contratos HTTP

### `GET /health`

**Response `200 OK`**
```json
{ "status": "ok" }
```
`Content-Type: application/json`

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

WHEN el cliente hace `GET /health`
THEN la respuesta es HTTP `200`
AND el body JSON es `{"status":"ok"}`

WHEN el servidor se inicia
THEN escucha en el puerto configurado (`PORT` o `:8080` por defecto)
