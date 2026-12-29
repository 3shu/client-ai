# client-ai

CLI local en Go que prepara, limita y registra sesiones de Claude Code sobre varios repositorios. No reemplaza a Claude Code ni es otro agente.

@context.md

## Fase actual: semana 10, con el plan aprobado

La semana 2 (`docs/plan-semana-2.md`) se cerró el 21 de diciembre de 2026: `internal/platform` cubre rutas, ejecutables, permisos, sandbox y procesos en macOS, Linux y Windows, y la CI de GitHub Actions pasa en los tres. La semana 3 (`docs/plan-semana-3.md`) se cerró el mismo día: `config show` identifica el repositorio y explica su política efectiva, con la CI en verde en los tres. La semana 4 (`docs/plan-semana-4.md`) se cerró el 22 de diciembre de 2026: `client-ai start` abre la instancia de cada ámbito con su política, con la CI en verde en los tres y sesiones reales en ambas instancias. Con ella se cierra el Foundation MVP. Las semanas 5 y 6 (`docs/plan-semanas-5-y-6.md`) se cerraron el mismo día: el orquestador clasifica las tareas y limita los subagentes, con la CI en verde en los tres y sesiones reales en ambas instancias; lo que no se probó en una sesión real está en su sección «Cierre». La semana 7 (`docs/plan-semana-7.md`) se cerró el mismo día: Claude propone memorias, una persona las aprueba y las sesiones siguientes del mismo proyecto las reciben, con la CI en verde en los tres y sesiones reales en ambas instancias. La semana 8 (`docs/plan-semana-8.md`) se cerró el 23 de diciembre de 2026: las tareas se crean, se retoman y se cierran con evidencia, con la CI en verde en los tres y sesiones reales en la instancia personal; la instancia de trabajo no se probó, como dice su sección «Cierre». El shell propio (`docs/plan-client-shell.md`) se cerró el 24 de diciembre de 2026 en la rama `client-shell`, con la CI en verde en los tres y sesiones reales en ambas instancias; en la de trabajo falta probar las tareas, como dice su sección «Cierre». La semana 9 (`docs/plan-week-9.md`) se cerró el 28 de diciembre de 2026 en la rama `week-9`: skills, y una revisión aparte antes de cerrar cada tarea, con la CI en verde en los tres; la revisión no se probó en una sesión real, como dice su sección «Close». El plan de la semana 10 (`docs/plan-week-10.md`) se aprobó el 29 de diciembre de 2026; se hace en la rama `week-10`, creada desde `main` después de fusionar `week-9`. La semana 11 no se empieza sin su plan aprobado.

## Cómo trabajar

- Responde en español. Escribe en inglés el código, los identificadores, los comentarios, los mensajes de commit, el README y los documentos nuevos. Los documentos que ya están en español se siguen editando en español.
- Antes de cambiar algo no trivial, presenta un plan corto y espera la aprobación.
- Trabaja en un solo hito a la vez, en el orden de `context.md`. No adelantes módulos de semanas posteriores.
- Lee la sección que corresponda de `docs/` antes de diseñar un módulo; no cargues los documentos completos sin necesidad.
- Si dos documentos se contradicen o falta una decisión, pregunta. No la inventes.
- Las decisiones nuevas de Mario se anotan en `context.md`.
- No hagas commit ni push sin que Mario lo pida.

## Fuentes, por orden de autoridad

1. Lo que Mario diga en la sesión.
2. Las decisiones confirmadas en `context.md`.
3. `docs/especificacion.md`, para alcance, arquitectura y roadmap.
4. `docs/politicas.md`, para el esquema YAML, la fusión de capas y los códigos de error. En esos temas prevalece sobre la especificación. Excepción: el bloque `claude` de `config.yaml`, que registra las dos instancias, está en la especificación.

## Reglas del producto que no se negocian

- `client-ai` nunca modifica `~/.claude`, el directorio de `claude-sdc` ni la configuración personal del desarrollador.
- Cada ámbito usa su propia instancia de Claude Code. Si la suya falla, se detiene; nunca usa la otra.
- Ningún dato, memoria o credencial pasa del ámbito personal al de trabajo, ni al revés.
- Todo se deniega salvo lo que permite la política. En restricciones gana la más estricta.
- Nunca se habilita `bypassPermissions`.
- Los secretos no se guardan en archivos, logs, fixtures ni en este repositorio.

## Al desarrollar este repositorio

- Las pruebas usan un directorio temporal como HOME y un ejecutable falso de Claude. Nunca leen ni escriben `~/.claude`, el directorio de `claude-sdc` ni `~/.client-ai` reales.
- No incluyas código, nombres de repositorios ni datos de SDC en ejemplos o pruebas.
- Este repositorio debe funcionar igual abierto con `claude` o con `claude-sdc`: no dependas de skills, MCP o ajustes que existan solo en una instancia.

## Convenciones de Go (se aplican al empezar a escribir código)

- Go para todo el producto. Cobra para la CLI, `modernc.org/sqlite` para no depender de CGO y YAML para configuración. Consulta antes de añadir otra dependencia.
- `cmd/client-ai` solo arranca el programa. La lógica vive en `internal/`, un paquete por módulo.
- Las diferencias entre macOS, Linux y Windows quedan en `internal/platform`, detrás de interfaces.
- Usa `filepath` y `os.UserHomeDir`; nunca rutas escritas a mano.
- Los procesos externos se lanzan con `exec.CommandContext` y argumentos separados, nunca a través de una shell.
- Los errores se envuelven con `%w` y dicen qué puede hacer el usuario. Los de configuración usan los códigos de `docs/politicas.md`.
- La lógica con reglas, como la fusión de políticas, se prueba con tablas de casos.

Antes de dar por terminado un cambio de código:

```
gofmt -l .
go vet ./...
go test ./...
```
