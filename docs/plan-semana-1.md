# Plan de la semana 1: Foundation y CLI

Aprobado por Mario el 21 de diciembre de 2026.

## Contexto

client-ai está en planificación. La semana 1 deja la base que usan los cuatro comandos del Foundation MVP: la estructura de `~/.client-ai/`, la lectura y validación de los YAML con los códigos `CFG-*`, el registro de proyectos, SQLite y los valores por defecto del producto (capa 1 y reglas fijas). Fuentes: `especificacion.md` (Producto y alcance, Arquitectura, Instancias, Orden de construcción, Criterios de aceptación) y `politicas.md` (Esquema YAML, Fusión por clave, Errores, Lugar en el roadmap).

**Qué entra en la semana 1:** `init`, `project add | list | info`, `config validate` y `doctor`.
**Qué no entra:** `start`, la fusión de capas y la identificación completa (`ID-201/202/204`, semana 3), el lanzador de Claude Code (semana 4) y el trabajo multiplataforma de fondo (semana 2). Solo se valida la sintaxis de las capas; no se combinan.

## Paquetes e interfaces

Se respeta el árbol de `especificacion.md`; en la semana 1 solo se crean estos paquetes.

| Paquete | Responsabilidad en la semana 1 | Tipos e interfaces principales |
| --- | --- | --- |
| `cmd/client-ai` | Solo llama a `cli.Execute()` | — |
| `internal/cli` | Comandos Cobra, salida y códigos de salida. Sin lógica | `Deps{Paths, Out, Err, Git, Prober, Store}`, `NewRootCmd(Deps)` |
| `internal/core` | Rutas de `~/.client-ai/`, lector YAML con posiciones, diagnósticos y `config.yaml` (incluido el bloque `claude`) | `Paths`, `Diagnostic{Code, File, Line, Col, Msg, Hint}`, `Diagnostics` (implementa `error`), `LoadYAML(path) (*yaml.Node, []Diagnostic)`, `Config`, `ClaudeInstance{Executable, ConfigDir}` |
| `internal/policy` | Tabla de claves de `policy` y `preferences`: tipo, valores, capas que la admiten, valor inicial y si es fija. Valida bloques (`CFG-002/003/004/008`). La fusión es de la semana 3 | `Key`, `Schema`, `Defaults()`, `ValidateBlock(layer, node) []Diagnostic` |
| `internal/organization` | Carga `organizations/<id>/*.yaml`; cada clave en su archivo (`CFG-004`), `id` igual a la carpeta, `personal` reservado, `remotes` obligatorio, estructura de `exceptions` | `Organization`, `LoadAll(paths)` |
| `internal/project` | Esquema de `projects/<id>.yaml`, registro (`Add`, `List`, `Get`), normalización de remotes, ruta única (`CFG-005`), organización existente (`POL-101`), `depends_on` del mismo ámbito | `Project`, `Registry`, `Git interface{ TopLevel(ctx, dir); RemoteURL(ctx, dir) }`, `NormalizeRemote(string)` |
| `internal/storage` | Abre SQLite (`modernc.org/sqlite`), migraciones embebidas con `PRAGMA user_version`, tablas de identidad | `Store`, `Open(path)`, `Migrate()`, `UpsertProject`, `ListProjects` |
| `internal/security` | Detector de secretos para `CFG-007` (lo reutilizarán los logs) y la lista de reglas fijas como datos | `LooksLikeSecret(key, value) bool`, `FixedRules` |
| `internal/claude` | Solo la comprobación de una instancia: ejecuta `<executable> auth status` con el entorno correcto y lee el JSON | `Prober interface{ AuthStatus(ctx, ClaudeInstance) (AuthStatus, error) }`, `AuthStatus{LoggedIn, ConfigDirectory}`, `InstanceEnv(base []string, inst) []string` |
| `internal/platform` | Mínimo: directorio home y permisos de archivos. El resto llega en la semana 2 | `HomeDir()`, `SecureDirPerm`, `SecureFilePerm` |

Notas:
- **Valores por defecto (capa 1):** la tabla de `politicas.md` §«policy: gana lo más restrictivo» y §«preferences» queda como datos en `internal/policy`, con `production: deny` y `required_steps: [verify]` marcados como fijos.
- **Permisos locales:** `~/.client-ai/` se crea con 0700 y los archivos con 0600. `init` nunca sobrescribe.
- **YAML:** `go.yaml.in/yaml/v3` (la continuación mantenida de `gopkg.in/yaml.v3`) para tener `yaml.Node` con línea y columna. La sugerencia de clave parecida se calcula con una distancia de edición propia, sin dependencia extra.
- **Pruebas de CLI:** Cobra en el mismo proceso con buffers; sin `testscript`.

## Registro de las dos instancias

En esta Mac, ambos alias usan el mismo ejecutable y solo cambia `CLAUDE_CONFIG_DIR`:

```yaml
# ~/.client-ai/config.yaml
schema_version: 1
claude:
  instances:
    personal:
      executable: /Users/3shumac/.local/bin/claude
      config_dir: /Users/3shumac/.claude
    work:
      executable: /Users/3shumac/.local/bin/claude
      config_dir: /Users/3shumac/.claude-sdc
  scopes:
    personal: personal
    sdc: work            # organización: instancia
logs:
  retention_days: 90
```

- **`init`** detecta el ejecutable con `exec.LookPath("claude")` y guarda la ruta absoluta. El `config_dir` de trabajo se pide con `--work-config-dir` o de forma interactiva; Go no puede leer alias.
- **`config_dir` es opcional en el esquema.** Si falta, el entorno que se pasa a Claude quita cualquier `CLAUDE_CONFIG_DIR` heredado. Si está, se fija con ese valor. En tu Mac se escribe explícito en las dos.
- **Validación estática** (`CFG-003`): rutas absolutas, sin `~`; el ejecutable existe; `scopes.personal` existe; cada organización registrada tiene instancia; dos instancias no comparten `config_dir` (`CFG-005`); una instancia no apunta a un ámbito ajeno.
- **`doctor`** ejecuta `auth status` en cada instancia con `exec.CommandContext`, comprueba `loggedIn: true` y que `configDirectory` coincida con el registrado. Si falla una, lo informa; nunca sugiere usar la otra.
- client-ai solo lee estos directorios (`stat`), nunca escribe en ellos.

## Tareas en orden

Cada tarea termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Guardar este plan en `docs/plan-semana-1.md`; anotar decisiones en `context.md`; cambiar «Fase actual» en `CLAUDE.md` | Solo cambian archivos Markdown | S |
| 1 | `go mod init github.com/3shu/client-ai` (comprobar antes `go version` ≥ 1.26), `cmd/client-ai/main.go`, raíz Cobra con `--version`; paquete `internal/testenv` | `go build ./...`; `client-ai --help` muestra la ayuda | S |
| 2 | `core.Paths` y `platform.HomeDir` | Prueba de tabla: con HOME temporal todas las rutas quedan dentro de él | S |
| 3 | `core.LoadYAML` y `Diagnostic`: `CFG-001` (línea y columna) y `CFG-006` | Fixtures con YAML roto y sin `schema_version`; formato igual al ejemplo de `politicas.md` | S |
| 4 | Esquema de `internal/policy` y `ValidateBlock`: `CFG-002` con sugerencia, `CFG-003`, `CFG-004`, `CFG-008`; nulo es error | Tabla de casos por clave y capa (`max_paralel_agents` sugiere `max_parallel_agents`, `preferences` en la organización da `CFG-004`, etc.) | S |
| 5 | Detector de secretos: `CFG-007` sin mostrar el valor | Casos con cadenas generadas que imitan formatos de token; el mensaje no contiene el valor | S |
| 6 | `config.yaml` con el bloque `claude` y su validación estática | Tabla: ruta con `~`, relativa, ejecutable inexistente, `config_dir` repetido, organización sin instancia | S |
| 7 | Carga de organizaciones | Fixtures de `acme` en directorio temporal: clave en archivo equivocado, `id` distinto de la carpeta, `personal` como id, sin `remotes`, excepción incompleta | S |
| 8 | Esquema y registro de proyectos; `NormalizeRemote` | Tabla de remotes (`git@…:x.git` = `https://…/x`); ruta repetida da `CFG-005`; organización inexistente da `POL-101` | S |
| 9 | `storage`: apertura, migraciones y tablas `organizations`, `projects`, `project_dependencies` | Migrar dos veces es idempotente; `user_version` correcto; base en directorio temporal | S |
| 10 | `client-ai init` (estructura, `config.yaml`, `--org` opcional con perfil y carpeta de organización) | Ejecutar dos veces no cambia nada; ningún archivo fuera del HOME temporal; permisos 0700/0600 en Unix | S |
| 11 | `client-ai project add <ruta> --org <id> \| --personal`, `project list`, `project info` | Repos Git temporales: sin flag explícito falla (nunca supone personal); `--personal` con remote de una organización falla con `ID-203`; escribe YAML y fila en SQLite | S |
| 12 | `client-ai config validate`: todos los archivos, todos los problemas a la vez, salida distinta de cero | Fixture con varios errores en varios archivos: aparecen todos | S |
| 13 | `client-ai doctor`: SO, Git, directorios y permisos, SQLite, configuración válida, diferencias entre YAML y SQLite, cada instancia | Con el Claude falso: sesión cerrada, directorio distinto, ejecutable ausente; un proyecto borrado del YAML aparece como diferencia; cada caso da su mensaje y salida distinta de cero | S |
| 14 | Cierre | Ejecución manual con `HOME=$(mktemp -d)`; después, solo con tu permiso, `client-ai doctor` con tu HOME real (solo lee) | S |

## Pruebas sin tocar tus configuraciones

- **`internal/testenv`**, usado por el `TestMain` de cada paquete que toca disco o procesos:
  - Crea un HOME temporal y fija `HOME`, `USERPROFILE` y `XDG_CONFIG_HOME` a él. Quita `CLAUDE_CONFIG_DIR`.
  - Deja en `PATH` solo el directorio del Claude falso y el de `git`. El `claude` real no es alcanzable.
  - Guarda el HOME real antes del cambio y falla si alguna ruta calculada cae dentro de él.
- **Claude falso:** un `main` pequeño en `internal/testenv/fakeclaude`, compilado con `go build` dentro del directorio temporal (`.exe` en Windows; sin scripts de shell). Responde `auth status` con JSON según variables de prueba (`FAKE_CLAUDE_LOGGED_IN`, etc.), usa `CLAUDE_CONFIG_DIR` o `$HOME/.claude` como `configDirectory`, y registra argumentos y entorno en un archivo. Así se prueba que la instancia personal no hereda `CLAUDE_CONFIG_DIR`.
- **Git:** repositorios temporales con `git init` y `git remote add`; nombres genéricos (`acme`, `my-app`), nada de SDC.
- **Secretos en fixtures:** se generan en la prueba con formato parecido y contenido falso; nunca valores reales.
- La base SQLite de las pruebas vive en `t.TempDir()`.

## Decisiones

Respondidas por Mario el 21 de diciembre de 2026; se anotan en `context.md` en la tarea 0:

| Tema | Decisión |
| --- | --- |
| Identificador de la organización | `sdc`: `organizations/sdc/`, `profiles/sdc.yaml`, `scopes.sdc: work`. Los ejemplos y pruebas siguen con nombres genéricos |
| Fuente de verdad de proyectos | El YAML manda. SQLite guarda una copia para consultas y claves foráneas; `project add` escribe ambos y `doctor` informa diferencias |
| Comprobación de instancias | Entra en la semana 1 (`doctor` con `auth status`). El lanzador sigue en la semana 4 |
| Código previo | Se empieza de cero |
| Módulo de Go | `github.com/3shu/client-ai` |
| `config_dir` personal | Explícito: `/Users/3shumac/.claude` |

Quedan abiertas, sin bloquear la semana 1: el nombre definitivo del producto (client-ai o sdc-cli) y el remote de la organización `sdc` para `init --org`, que se escribe solo en tu `~/.client-ai`, nunca en el repositorio.

## Verificación final de la semana

1. `gofmt -l .` vacío, `go vet ./...` y `go test ./...` en verde.
2. Con HOME temporal: `init`, `project add` de un repo de prueba, `project list`, `config validate` y `doctor` con el Claude falso.
3. Con tu permiso: `client-ai doctor` real muestra ambas instancias con `loggedIn` y su directorio, sin modificar `~/.claude` ni `~/.claude-sdc` (comprobar fechas de modificación antes y después).
