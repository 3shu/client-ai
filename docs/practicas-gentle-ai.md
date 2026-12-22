# Prácticas de gentle-ai en client-ai

Mario fijó el objetivo el 21 de diciembre de 2026: tomar las mejores prácticas de [gentle-ai](https://github.com/Gentleman-Programming/gentle-ai) y llevarlas a `client-ai`.

Revisado sobre el commit `ea03701` (20 de diciembre de 2026): documentos principales, orquestador de Claude Code y código de permisos. No se leyó el repositorio completo. Se adaptan ideas, no se copia código ni texto; si algún día se copia, su licencia MIT exige conservar el aviso de copyright.

Cuando una práctica choca con las reglas de `CLAUDE.md`, ganan las reglas. Cada semana, al preparar su plan, se vuelve a leer la parte de gentle-ai que le corresponde.

## Qué se adopta

| Semana | Práctica | Fuente en gentle-ai |
| --- | --- | --- |
| 4 | Lista de denegación para `.env`, `~/.ssh`, claves y credenciales | `internal/components/permissions/inject.go` |
| 4 | Memoria asociada al proyecto identificado; nunca se adivina el proyecto | `docs/engram.md` |
| 4 | Un fallo de memoria no bloquea ni sustituye la respuesta | Protocolo de Engram |
| 4 | Probar el agente real con un modelo simulado: sin cuenta, sin costo y repetible | `docs/testing-agents-deterministically.md` |
| 5 y 6 | Trabajar sin subagentes por defecto; delegar solo por un motivo que se pueda nombrar | `docs/trigger-rules.md` |
| 5 y 6 | Pasar la especificación por referencia, sin parafrasearla | `README.md` |
| 5 y 6 | Seguir con el trabajo autorizado; parar solo ante una decisión humana, una denegación o un límite | `docs/work-continuity.md` |
| 7 | Guardar decisiones y hallazgos durante el trabajo, no solo al final | Protocolo de Engram |
| 8 | Prueba primero: una prueba que falla por cada regla pedida | `docs/intended-usage.md` |
| 8 | Un solo documento retomable, y solo si la tarea no se puede retomar con el diff | `docs/intended-usage.md` |
| 9 | Las skills se pasan por su ruta exacta; el subagente las lee completas | `docs/skill-registry.md` |
| 9 | Revisión sobre un cambio congelado, según el riesgo y con una sola corrección | `docs/review-authority-threat-model.md` |

La especificación ya recoge varias: delegar por una razón concreta, congelar los cambios antes de revisar y permitir una corrección controlada.

## Qué no se adopta

| Práctica | Motivo |
| --- | --- |
| `defaultMode: bypassPermissions` en Claude Code | Prohibido por las reglas del producto |
| Instalar escribiendo en `~/.claude` | `client-ai` pasa la configuración por sesión |
| Buscar en la memoria de todos los proyectos cuando el usuario lo pide | Rompería la separación entre ámbitos |
| Sincronizar la memoria con un servidor | Fuera del alcance: los datos son locales |
| Compatibilidad con otros agentes, personalidades, temas y telemetría | El producto solo abre Claude Code |

## Propuestas para la especificación

Pendientes de Mario. No bloquean la semana 4.

- [x] **Flujo de una funcionalidad nueva (semana 8).** Aprobado el 22 de diciembre de 2026. Hoy pide propuesta, especificación, diseño y tareas. Gentle-ai retiró su flujo equivalente (SDD) en la versión 4. Propuesta: un único documento por tarea, y solo cuando haga falta para retomarla.
- [x] **Reparto por roles (semanas 5 y 6).** Aprobado el 22 de diciembre de 2026. Hoy existen Implementer, Tester y Documenter. Gentle-ai desaconseja dividir así un mismo cambio. Propuesta: un solo agente escribe código, pruebas y documentación de cada unidad; Explorer y los revisores siguen separados.
