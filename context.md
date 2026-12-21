# Contexto de client-ai

Actualizado el 21 de diciembre de 2026 (cierre de la semana 3).

## Qué se construye

Un desarrollador ejecuta `client-ai start` dentro de un repositorio. La herramienta identifica a qué ámbito pertenece, calcula la política efectiva, abre la instancia correcta de Claude Code con esa configuración y guarda un resumen al cerrar.

- **Carpeta del proyecto:** `/Users/3shumac/Documents/apps/go/client-ai`
- **Desarrollo:** macOS. El producto también debe funcionar en Linux y Windows.
- **Estado:** semana 1 cerrada el 21 de diciembre de 2026 (`docs/plan-semana-1.md`). Semana 2 cerrada el mismo día (`docs/plan-semana-2.md`), con la CI en verde en macOS, Linux y Windows. Semana 3 cerrada el mismo día (`docs/plan-semana-3.md`), también con la CI en verde. Siguiente: plan de la semana 4.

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

## Propuestas sin confirmar

- El producto y el comando se llaman `client-ai`, igual que la carpeta.
- El Security Reviewer usa Opus, o Sonnet si la política no permite Opus.
- Los documentos de cada tarea se versionan en el repositorio donde se trabaja.
- El modelo principal se elige automáticamente solo con `client-ai start --task "…"`.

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
- `docs/politicas.md`: copia de las [políticas y configuración por capas](https://claude.ai/artifact/Sw4tdgKQWd3xDav5rbxrFX).
- El [diseño del orquestador](https://claude.ai/artifact/EjL5SVZMr9FGdnRCRmmFcb) sigue en redacción y todavía no tiene copia aquí.

Las copias son del 21 de diciembre de 2026 y no se actualizan solas.

## Código previo

Existe una primera versión de los cuatro comandos en los archivos del proyecto de Claude. Se escribió antes de decidir que no se escribiera código todavía y no se ha copiado a esta carpeta. Mario decidió empezar de cero el 21 de diciembre de 2026.
