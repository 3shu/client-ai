# Contexto de client-ai

Actualizado el 28 de diciembre de 2026 (semana 9 cerrada).

## Qué se construye

Un desarrollador ejecuta `client-ai start` dentro de un repositorio. La herramienta identifica a qué ámbito pertenece, calcula la política efectiva, abre la instancia correcta de Claude Code con esa configuración y guarda un resumen al cerrar.

**Objetivo:** llevar a esta herramienta las mejores prácticas de [gentle-ai](https://github.com/Gentleman-Programming/gentle-ai), dentro de las reglas de aislamiento y permisos de `CLAUDE.md`. Qué se adopta, qué no y en qué semana está en `docs/practicas-gentle-ai.md`.

- **Carpeta del proyecto:** `/Users/3shumac/Documents/apps/go/client-ai`
- **Desarrollo:** macOS. El producto también debe funcionar en Linux y Windows.
- **Estado:** semana 1 cerrada el 21 de diciembre de 2026 (`docs/plan-semana-1.md`). Semana 2 cerrada el mismo día (`docs/plan-semana-2.md`), con la CI en verde en macOS, Linux y Windows. Semana 3 cerrada el mismo día (`docs/plan-semana-3.md`), también con la CI en verde. Semana 4 cerrada el 22 de diciembre de 2026 (`docs/plan-semana-4.md`), con la CI en verde y sesiones reales en ambas instancias; con ella se cierra el Foundation MVP. Semanas 5 y 6 cerradas el mismo día (`docs/plan-semanas-5-y-6.md`), con la CI en verde y sesiones reales en ambas instancias; los escalamientos, los bloqueos y que el perfil no baje no se probaron en una sesión real. Semana 7 cerrada el mismo día (`docs/plan-semana-7.md`), con la CI en verde y sesiones reales en ambas instancias. Semana 8 cerrada el 23 de diciembre de 2026 (`docs/plan-semana-8.md`), con la CI en verde y sesiones reales solo en la instancia personal; falta probarla en la de trabajo. Shell propio cerrado el 24 de diciembre de 2026 (`docs/plan-client-shell.md`), en la rama `client-shell`, con la CI en verde y sesiones reales en ambas instancias; en la de trabajo falta probar las tareas. Semana 9 cerrada el 28 de diciembre de 2026 (`docs/plan-week-9.md`), en la rama `week-9`, con la CI en verde y una sesión real en cada instancia, pero sin ninguna tarea: la revisión solo se probó con el modelo simulado.

## Las dos instancias de Claude Code

| Ámbito        | Se abre con  | Instancia en client-ai | Uso                        |
| ------------- | ------------ | ---------------------- | -------------------------- |
| Personal      | `claude`     | `personal`             | Repositorios propios       |
| Trabajo (SDC) | `claude-sdc` | `work`                 | Repositorios de la empresa |

Hay dos relaciones distintas con estas instancias:

1. **Para desarrollar client-ai** se puede usar cualquiera. Ambas leen el `CLAUDE.md` y el `context.md` de esta carpeta. No comparten historial, así que lo importante se anota aquí.
2. **Como función del producto,** client-ai elige la instancia según el proyecto registrado.

Configuración propuesta al principio. La real de esta Mac, ya validada con `doctor`, está en `docs/plan-semana-1.md` §«Registro de las dos instancias»:

```yaml
# ~/.client-ai/config.yaml
claude:
  instances:
    personal:
      executable: claude
    work:
      executable: claude
      config_dir: <ruta absoluta que usa claude-sdc>
  scopes:
    personal: personal
    sdc: work
```

Puntos técnicos:

- Si `claude-sdc` es un alias o una función de la shell, un programa en Go no puede ejecutarlo. Hay que guardar el ejecutable y las variables que define por dentro.
- `CLAUDE_CONFIG_DIR` separa las instancias. Debe ser una ruta absoluta, sin `~`.
- Al abrir la instancia personal hay que eliminar cualquier `CLAUDE_CONFIG_DIR` heredado. Si no, al ejecutar client-ai desde una terminal con el entorno de trabajo se abriría la instancia equivocada.
- `claude auth status` informa en JSON el directorio (`configDirectory`) y si hay sesión (`loggedIn`). `doctor` puede usarlo. Comprobado en Claude Code 2.1.354 para Linux; falta comprobarlo en macOS.
- Sandbox según la documentación de Claude Code: en macOS no requiere instalar nada; en Linux y WSL2 requiere `bwrap` y `socat`; en Windows nativo no existe. `doctor` lo informa como aviso.

### Datos de esta Mac por completar

- Definición de `claude-sdc`: claude-sdc is an alias for CLAUDE_CONFIG_DIR=~/.claude-sdc /Users/3shumac/.local/bin/claude
- Definición de `claude`: claude is an alias for CLAUDE_CONFIG_DIR=~/.claude claude
- `configDirectory` de `claude`: /Users/3shumac/.claude
- `configDirectory` de `claude-sdc`: /Users/3shumac/.claude-sdc
- Versión de Claude Code en cada una: 2.1.354 ambas

## Decisiones confirmadas por Mario

- La primera versión cubre el ámbito personal y una empresa, aislados entre sí.
- El MVP piloto se instala con `go install`; los binarios llegan en la versión 1.0.
- Primero la base y luego el orquestador, en unas 11 semanas.
- El producto funciona con las dos instancias, `claude` y `claude-sdc`.
- El identificador de la organización es `sdc` (`organizations/sdc/`, `profiles/sdc.yaml`, `scopes.sdc: work`). Ejemplos y pruebas usan nombres genéricos.
- Los proyectos se definen en `projects/<id>.yaml`, que es la fuente de verdad. SQLite guarda una copia para consultas; `doctor` informa diferencias.
- `doctor` comprueba las dos instancias con `claude auth status` desde la semana 1. El lanzador sigue en la semana 4.
- El código se empieza de cero; la primera versión no se reutiliza.
- El módulo de Go es `github.com/3shu/client-ai`, con `go 1.25.0` en `go.mod` (la versión instalada es 1.25.5).
- `config.yaml` registra `config_dir` explícito en las dos instancias: `/Users/3shumac/.claude` y `/Users/3shumac/.claude-sdc`.
- El plan de la semana 1 está aprobado: `docs/plan-semana-1.md`.
- El remote de la organización `sdc` lo eligió Mario el 21 de diciembre de 2026 y está escrito solo en su `~/.client-ai`, nunca en este repositorio.
- `~/.client-ai` real creado con `init --org sdc` el 21 de diciembre de 2026; `doctor` dio todo en orden y no cambió nada en `~/.claude` ni en `~/.claude-sdc`.
- El plan de la semana 2 está aprobado (21 de diciembre de 2026): `docs/plan-semana-2.md`.
- `golang.org/x/sys` se usa directamente para las ACL de Windows y los grupos de procesos.
- El almacén de secretos del sistema queda fuera de la semana 2; se decide cuando haya un primer secreto que guardar.
- El control de procesos (`platform.Start` y `Terminate`) se hace en la semana 2, antes del lanzador.
- En macOS y Windows las rutas se comparan siempre sin distinguir mayúsculas.
- Mario hace el push que activa la CI.
- Windows ARM64 solo se compila en la CI; no se ejecutan pruebas en ARM64.
- El plan de la semana 3 está aprobado (21 de diciembre de 2026): `docs/plan-semana-3.md`.
- La empresa puede conceder excepciones por repositorio, con vencimiento.
- Si una tarea pide un modelo no autorizado, se ajusta con un aviso, como en las demás capas.
- Una excepción sobre un proyecto registrado en otro ámbito es `POL-103`. Si el proyecto no está registrado en esta computadora, se ignora.
- `network.allowed_hosts` admite el nombre exacto y `*.dominio`, que cubre los subdominios pero no el dominio mismo.
- De `preferences.tools` se quitan las herramientas de servidores MCP no permitidos (`mcp__<servidor>__…`); las demás pasan como preferencia y no conceden permisos.
- `ID-204` (tareas con varios repositorios) se implementa con el primer comando que acepte más de un proyecto.
- La confirmación de `ID-201` llega con `start` (semana 4); hasta entonces es un error.
- El objetivo es adoptar las mejores prácticas de gentle-ai (21 de diciembre de 2026). No se adoptan `bypassPermissions`, la escritura en `~/.claude` ni la búsqueda de memoria entre ámbitos.
- Las sesiones de `client-ai` no cargan los ajustes personales de la instancia (`settings.json` y sus plugins); los del repositorio se conservan.
- El plan de la semana 4 está aprobado (21 de diciembre de 2026): `docs/plan-semana-4.md`.
- El resumen de sesión contiene el último mensaje de Claude y los datos de Git; no se pide a Claude que lo redacte.
- `start` exige Claude Code 2.1.354 como mínimo y acepta las versiones posteriores.
- En la semana 4 no se carga ningún servidor MCP; se avisa si la política permite alguno. Falta decidir dónde se guarda la definición autorizada de cada servidor.
- La política admite `workspace.additional_directories`, vacía por defecto, para abrir a los comandos carpetas como las cachés de herramientas (21 de diciembre de 2026).
- Claude Code real solo se usa en la comprobación manual de la tarea 1 de la semana 4, con HOME temporal y modelo simulado. Las pruebas automáticas siguen con el ejecutable falso.
- El plan de las semanas 5 y 6 está aprobado (22 de diciembre de 2026): `docs/plan-semanas-5-y-6.md`.
- Las tareas se clasifican con reglas simples y el criterio de Claude, no con las seis puntuaciones de la especificación.
- Hay cinco roles: Explorer, Implementer, Reviewer, Architect y Security Reviewer. El Implementer escribe también pruebas y documentación; `tester` y `documenter` siguen siendo claves válidas, sin efecto y con aviso.
- El presupuesto limita los subagentes por tarea: 0, 2, 4 o 6 según el perfil. Los tokens se registran si se pueden leer; no se estima el costo previo.
- Escalar a un modelo superior exige un motivo escrito. Al superar `max_escalations` se bloquea y se pide una decisión.
- El Security Reviewer usa Opus, o Sonnet si la política no permite Opus.
- El modelo principal se elige automáticamente solo con `client-ai start --task "…"`; `--model` gana.
- El perfil de una tarea solo sube durante la sesión, y cada solicitud de la persona reinicia los contadores. Un Reviewer y un Security Reviewer por solicitud no cuentan para el presupuesto.
- `preferences.topology` admite solo `auto` y `solo`. Los workflows y los *forks* de Claude Code quedan desactivados en todas las sesiones.
- `client-ai` lee, sin modificarla, la transcripción de los subagentes para obtener los tokens.
- Los subagentes trabajan en paralelo solo para leer: se comprobó que, en un worktree, un comando todavía puede escribir en la copia principal (22 de diciembre de 2026).
- El plan de la semana 7 está aprobado (22 de diciembre de 2026): `docs/plan-semana-7.md`. La memoria usa los hooks actuales, sin servidor MCP propio.
- La memoria automática de Claude Code se desactiva en las sesiones de `client-ai`.
- Toda memoria propuesta por Claude necesita la aprobación de una persona, también las de arquitectura.
- La memoria es solo por proyecto; la compartida entre proyectos de una organización queda para cuando haga falta.
- Se añade `memory remove`, que borra de verdad.
- Los textos de la memoria se guardan en SQLite, sin archivos Markdown ni tabla `decisions`.
- El usuario decide si `.client-ai` se versiona en cada repositorio. Si decide que no, se incluye en su `.gitignore` (22 de diciembre de 2026).
- El plan de la semana 8 está aprobado (22 de diciembre de 2026): `docs/plan-semana-8.md`. Hay un solo documento por tarea, en `.client-ai/work/` del repositorio, y el estado está en SQLite.
- La pregunta de versionar se hace una vez por proyecto, al usar `--task` o `--resume` por primera vez. `project.artifacts: local` significa «en el repositorio, sin versionar», no `~/.client-ai/work/`.
- Solo `start --task` crea tareas, y su texto se guarda en SQLite para poder retomarlas.
- Una tarea se cierra solo con evidencia vigente, que obtiene la persona con `workflow verify`, no el agente.
- Claude elige el flujo de cada tarea; `client-ai` no clasifica su tipo ni registra cada paso. De los comandos `workflow` de la especificación queda `verify`, y se añaden `list` y `drop`.
- La política del repositorio se cumple antes que nada: con `permissions.execute: deny` y `test_command` definido, una tarea no se verifica ni se cierra con evidencia escrita; solo se puede descartar (22 de diciembre de 2026).
- La CI ejecuta las pruebas de macOS en `macos-15-intel`, porque GitHub no asignaba runners arm64 por falta de capacidad. En macOS arm64 la CI solo compila (23 de diciembre de 2026).
- `client-ai` tendrá una interfaz propia (*client-shell*): conversación, cuadro de texto y panel de estado a la derecha, con Claude Code por debajo y sin mostrar su interfaz. Se hace en la rama `client-shell`, después de cerrar la semana 8. El plan está aprobado (23 de diciembre de 2026): `docs/plan-client-shell.md`.
- La primera versión del shell incluye conversación, permisos, preguntas de Claude, interrumpir, retomar tareas y el panel. Quedan para después los diffs con color, `@archivo` y pegar imágenes.
- `client-ai start` se conserva como está.
- Bubble Tea, Lip Gloss y Bubbles se aprueban como dependencias para el shell.
- `client-ai` sin argumentos abre el shell, y registrar un repositorio desde él equivale a confiar en ese repositorio.
- En este repositorio, el README y los documentos nuevos van en inglés; los que ya están en español no se traducen por ahora.
- El shell usa `claude -p` con `stream-json` y una herramienta MCP local, solo para permisos y preguntas (opción A). Es la única excepción a no cargar servidores MCP.
- `client-ai` usa inglés por defecto y pregunta al empezar si se quiere en español, por ámbito: el personal puede usar un idioma distinto al de SDC. En español cambian su interfaz y la conversación; código, comentarios, documentación y todo lo que se escribe en el repositorio va siempre en inglés.
- Al abrir el shell se añade `preferences.language` a un perfil existente si le falta, sin cambiar nada más (24 de diciembre de 2026).
- La autonomía de los comandos y las cachés de Go y Node se eligen una vez, al crear el perfil personal, y valen para todos los repositorios personales. Los avisos `AVI-305` se aceptan cada vez que se abre el shell (24 de diciembre de 2026).
- Un repositorio sin registrar pregunta siempre `personal` o `work` y, si es `work`, siempre el nombre, aunque se repita. Solo `sdc` usa la instancia de `claude-sdc`; cualquier otro nombre (`joml`, `work`…) usa la instancia personal y se distingue por una etiqueta del repositorio. Sustituye al nombre único que se guardaba en `labels` (24 de diciembre de 2026).
- Cada repositorio se maneja por separado (24 de diciembre de 2026). Al registrarlo desde el shell se pregunta siempre su idioma y, si usa la instancia personal, también la autonomía de los comandos y las cachés de Go y Node. Se guarda en `projects/<id>.yaml` y sustituye a lo del perfil, también para ampliarlo. En una organización, la autonomía y las cachés las sigue fijando su política. Los ya registrados siguen con su perfil. Sustituye a la elección única del perfil personal y al idioma solo por ámbito.
- Un comando de terminal aprobado con «sí» en el shell no se vuelve a preguntar en ese repositorio, tampoco en otras sesiones; «una vez» no se recuerda (24 de diciembre de 2026). Vale solo para el comando exacto. Se guarda en SQLite, nunca si parece contener un secreto. `client-ai permissions` los muestra y `client-ai permissions clear` los olvida.
- `client-ai rmp <id>` quita un proyecto de client-ai sin tocar su repositorio (24 de diciembre de 2026).
- La revisión de la semana 9 se hace en una sesión aparte de Claude Code, de solo lectura y en la misma instancia, no con subagentes de la sesión que escribió el código (24 de diciembre de 2026).
- El plan de la semana 9 está aprobado (24 de diciembre de 2026): `docs/plan-week-9.md`. El riesgo medio también exige revisión; los hallazgos graves y medios impiden cerrar; se ofrece una sola corrección; aceptar un hallazgo exige un motivo, y el riesgo alto, siempre la aprobación de una persona.
- El catálogo tiene siete skills, incluidas en el binario, y las de cada ámbito van en `~/.client-ai/skills/<ámbito>/`.
- La semana 9 se cierra sin haber probado la revisión en una sesión real (28 de diciembre de 2026). Queda pendiente cerrar una tarea con su revisión en cada instancia, antes de repartirlo en SDC.
- Las pruebas de evasión de la semana 10 se ejecutan en la CI de los tres sistemas, con Claude Code real y modelo simulado (29 de diciembre de 2026). Las demás pruebas automáticas siguen con el ejecutable falso.
- El plan de la semana 10 está aprobado (29 de diciembre de 2026): `docs/plan-week-10.md`. Las credenciales del entorno nunca llegan a la sesión, sin excepciones; editar `.claude/` o la carpeta de hooks de Git siempre pregunta, y los comandos no pueden escribir ahí; si un repositorio debilita el sandbox y no se puede anular, la sesión no se abre.
- La CI usa una versión fija de Claude Code en cada ejecución y la última una vez por semana. Se ejecuta en los PR y en los push a `main`, no en cada push de una rama; por eso el PR de cada semana se abre como borrador desde el principio. Los backups y `retention_days` pasan a la semana 11.
- Lo usarán Mario y quizá unas cuatro personas del equipo de SDC.

## Propuestas sin confirmar

- El producto y el comando se llaman `client-ai`, igual que la carpeta.

## Vocabulario

- **Ámbito:** `personal` o una organización. Es la frontera de aislamiento.
- **Organización:** la empresa dueña de un conjunto de repositorios.
- **Proyecto:** un repositorio registrado, que pertenece a un solo ámbito.
- **Perfil:** preferencias que se aplican según el ámbito; se deduce, no se declara.
- **Instancia:** una instalación configurada de Claude Code, con su cuenta y su directorio.
- **Política efectiva:** el resultado de combinar producto, perfil, organización, repositorio y tarea.

## Orden de construcción

| Semana | Fase                                                                     |
| ------ | ------------------------------------------------------------------------ |
| 1      | Foundation y CLI: configuración, registro, SQLite y permisos por defecto |
| 2      | Multiplataforma                                                          |
| 3      | Perfiles y Policy Resolver                                               |
| 4      | Claude Adapter e instancias; cierra el Foundation MVP                    |
| 5 y 6  | Orquestador                                                              |
| 7      | Memoria                                                                  |
| 8      | Workflow                                                                 |
| 9      | Skills y revisión                                                        |
| 10     | Seguridad                                                                |
| 11     | Integración y piloto                                                     |

El Foundation MVP incluye `init`, `project add`, `doctor` y `start`.

## Documentos

- `docs/primeros-pasos.md`: preparación de la carpeta y primera sesión.
- `docs/especificacion.md`: copia de la [especificación](https://claude.ai/artifact/Nf5Xi1oFh48okkAda7u47E).
- `docs/practicas-gentle-ai.md`: prácticas de gentle-ai que se adoptan, por semana.
- `docs/plan-semana-4.md`: plan de la semana 4, cerrada.
- `docs/plan-semanas-5-y-6.md`: plan de las semanas 5 y 6, cerradas.
- `docs/plan-semana-7.md`: plan de la semana 7, cerrada.
- `docs/plan-semana-8.md`: plan de la semana 8, cerrada.
- `docs/plan-client-shell.md`: plan del shell propio, cerrado.
- `docs/plan-week-9.md`: plan de la semana 9, en inglés, cerrada.
- `docs/plan-week-10.md`: plan de la semana 10, en inglés, aprobado.
- `docs/politicas.md`: copia de las [políticas y configuración por capas](https://claude.ai/artifact/Sw4tdgKQWd3xDav5rbxrFX).
- El [diseño del orquestador](https://claude.ai/artifact/EjL5SVZMr9FGdnRCRmmFcb) sigue en redacción y todavía no tiene copia aquí.

Las copias son del 21 de diciembre de 2026 y no se actualizan solas.

## Código previo

Existe una primera versión de los cuatro comandos en los archivos del proyecto de Claude. Se escribió antes de decidir que no se escribiera código todavía y no se ha copiado a esta carpeta. Mario decidió empezar de cero el 21 de diciembre de 2026.
