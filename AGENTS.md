# challengeTNRafael

## Stack
- Go 1.22+
- testing + testify
- Arquitectura hexagonal (ports & adapters)

## Capas
- `internal/domain` — entidades y errores de negocio
- `internal/application/ports` — contratos inbound/outbound
- `internal/application/usecase` — casos de uso
- `internal/adapters` — HTTP, persistencia, etc.
- `internal/di` — wiring de dependencias
- `cmd/api` — entrypoint

## Reglas
- No inventar APIs fuera de `specs/`
- Dependencias apuntan hacia adentro (domain no conoce adapters)
- Tests verdes antes de cerrar una feature
- Commits solo si el usuario lo pide

## Specs (SDD)
Cada feature vive en `specs/<feature>/spec.md`. Plantilla: `specs/_template/spec.md`.

Una spec útil incluye:
1. Objetivo
2. Out of scope
3. Diseño / notas (persistencia, IDs, refs a código)
4. Contratos HTTP (método, path, JSON, status)
5. Errores de dominio → HTTP
6. Requisitos funcionales (observabilidad)
7. Documentación en `READMECHALLENGE.md` (funcionalidad + diagrama de flujo por endpoint)
8. Acceptance criteria (WHEN/THEN)

Specs Merchant Orchestration (challenge Tiendanube — fuente README-es-ar):
- `specs/merchant-orchestration` — overview + mapa de tareas
- `specs/numerator-id-generation` — IDs vía Numerator (CAS + GetWithLock)
- `specs/create-transaction` — orquestación transaction + receivable + fees
- `specs/query-transactions` — lecturas proxy contra json-server
## Flujo SDD
1. Spec en `specs/<feature>/spec.md` (copiar `_template` si es nueva)
2. Plan Mode → plan + tasks
3. Implementar contra la spec (sin inventar contratos)
4. Verificar acceptance criteria + `go test ./...`
