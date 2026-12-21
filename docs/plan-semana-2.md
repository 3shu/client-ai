# Plan de la semana 2: Multiplataforma

Aprobado por Mario el 21 de diciembre de 2026.

## Contexto

La semana 1 dejó `init`, `project add | list | info`, `config validate` y `doctor` funcionando en macOS. El código ya compila y pasa `go vet` con `GOOS=linux` y `GOOS=windows`, pero solo se ha ejecutado en macOS. La especificación pide para esta semana «interfaces por sistema e integración continua en los tres» (`especificacion.md` §«Plataformas e instalación» y §«Orden de construcción»).

Pendientes que la semana 1 dejó marcados para la semana 2:

- `platform.IsExecutable` acepta cualquier archivo en Windows; falta mirar la extensión.
- `doctor` no comprueba permisos en Windows (solo avisa).
- Tres funciones distintas comparan rutas (`sameDir` en `cli/init.go`, `canonical` en `project/project.go` y el `EvalSymlinks` de `core/config.go`). Ninguna tiene en cuenta mayúsculas: en Windows y en el disco por defecto de macOS, `C:\Repo` y `c:\repo` son la misma carpeta, y hoy `CFG-005` no lo detectaría.

**Qué entra:** las interfaces de `internal/platform` que usan los comandos existentes y `doctor`, la detección (no el uso) del sandbox, el control de procesos que necesitará el lanzador, y la integración continua en macOS, Linux y Windows.

**Qué no entra:** `start`, la fusión de capas (semana 3), lanzar Claude Code (semana 4), imponer el sandbox o endurecerlo (semanas 4 y 10), y binarios o instaladores (versión 1.0).

## Interfaces de `internal/platform`

Un archivo por sistema con etiquetas de compilación (`platform_unix.go`, `platform_darwin.go`, `platform_linux.go`, `platform_windows.go`). El resto del código no usa `runtime.GOOS`.

| Componente | Qué hace | macOS | Linux | Windows |
| --- | --- | --- | --- | --- |
| Rutas | `SamePath(a, b)` y `CanonicalPath(p)`: resuelve enlaces y compara sin distinguir mayúsculas donde el sistema no las distingue | Sin distinguir mayúsculas (APFS por defecto); ver decisión 4 | Distingue | No distingue; además unidad y rutas UNC |
| Ejecutables | `IsExecutable(path, info)` | Bit de ejecución | Bit de ejecución | Extensión en `PATHEXT` (`.exe`, `.cmd`…) |
| Permisos | `SecureDir(path)`, `SecureFile(path)` al crear y `CheckPrivate(root) []Finding` para `doctor` | 0700 / 0600 | 0700 / 0600 | ACL protegida: solo el usuario actual, SYSTEM y Administradores |
| Sandbox | `Sandbox() SandboxInfo{Available, Mechanism, Detail}`. Solo informa; `doctor` lo muestra | Seatbelt (`/usr/bin/sandbox-exec`) | `bwrap` en el `PATH` | No disponible: `doctor` avisa que `start` pedirá aprobación para cada comando |
| Procesos | `Prepare(cmd)` antes de arrancar y `Terminate(cmd, gracia)` para cerrar al hijo y a sus descendientes | Grupo de procesos, `SIGINT` y luego `SIGKILL` | Igual que macOS | Grupo de procesos nuevo, `CTRL_BREAK_EVENT` y luego terminar |

Notas:

- **Cambios en los comandos:** `init`, `project add`, `config validate` y `doctor` pasan a usar estas funciones. El comportamiento en macOS no cambia salvo la comparación de rutas.
- **Variables de entorno:** `claude.InstanceEnv` ya ignora mayúsculas en Windows; se pasa la regla a `platform` y se prueba allí.
- **Procesos:** se prueban con el Claude falso, que gana un modo «esperar hasta recibir la señal». Nada lanza el Claude real.
- **Sandbox:** el mecanismo de Linux (`bwrap`) se confirma contra la documentación de Claude Code antes de escribirlo. Si no se puede confirmar, `doctor` lo informa como «sin comprobar».

## Integración continua

`.github/workflows/ci.yml` en GitHub Actions, en cada push y pull request:

- Matriz `macos-latest`, `ubuntu-latest` y `windows-latest`, con la versión de Go de `go.mod`.
- En cada uno: `gofmt -l .` (solo en Linux), `go vet ./...` y `go test ./...`.
- Compilación cruzada de `cmd/client-ai` para `darwin`, `linux` y `windows` en `amd64` y `arm64`.
- Sin secretos ni acceso a Claude real: las pruebas usan `internal/testenv`.

El archivo se escribe y se valida aquí, pero solo corre cuando Mario haga push.

## Tareas en orden

Cada tarea termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `GOOS=linux` y `GOOS=windows go vet ./...`.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Guardar este plan aprobado; anotar decisiones en `context.md`; cambiar «Fase actual» en `CLAUDE.md` | Solo cambian archivos Markdown | S |
| 1 | Separar `platform` por sistema; `SamePath` y `CanonicalPath`; sustituir las tres funciones actuales | Tabla de casos: enlaces, `..`, mayúsculas, unidad y UNC (las de Windows con `//go:build windows`); `CFG-005` detecta la misma carpeta escrita con otras mayúsculas | S |
| 2 | `IsExecutable` con `PATHEXT` en Windows | Tabla: `claude.exe`, `claude.cmd`, `claude` sin extensión, carpeta | S |
| 3 | Permisos: `SecureDir`, `SecureFile`, `CheckPrivate`; `doctor` deja de avisar en Windows | Unix: archivo 0644 aparece en `doctor`. Windows: ACL con «Todos» aparece en `doctor`; lo creado por `init` no | S |
| 4 | Detección del sandbox y fila nueva en `doctor` | Prueba por sistema con `PATH` controlado: con y sin `bwrap` en Linux | S |
| 5 | Control de procesos: `Prepare` y `Terminate` | Con el Claude falso en espera: termina con la señal, y si la ignora se cierra tras la gracia; no queda ningún proceso hijo | S |
| 6 | `testenv` en Windows: `PATH`, `USERPROFILE`, `git.exe`, Claude falso `.exe` | La suite completa pasa en Windows en la CI | S |
| 7 | `.github/workflows/ci.yml` | `actionlint` si está disponible; si no, revisión manual. Primera ejecución tras el push de Mario | S |
| 8 | Cierre | CI verde en los tres; `doctor` real en tu Mac sigue en orden y no toca `~/.claude` ni `~/.claude-sdc` | S |

## Cierre

Semana cerrada el 21 de diciembre de 2026. La CI (ejecución 2, commit `5c318f1`) pasó en verde: pruebas en macOS, Linux y Windows, y compilación de los seis binarios. La primera ejecución falló en Windows por pruebas de la semana 1 que suponían rutas de Unix (separador `/`, rutas como `/src/x`, fecha de modificación de carpetas); se corrigieron las pruebas, no el producto.

## Cómo quedó (21 de diciembre de 2026)

Cambios respecto al plan, ninguno de alcance:

- **Permisos:** `SecureDir` quedó como `platform.MkdirPrivate`. En Windows basta proteger cada carpeta: los archivos heredan su ACL, así que no hace falta `SecureFile`.
- **Procesos:** en lugar de `Prepare` y `Terminate` sueltos, `platform.Start(cmd)` devuelve un `Process` con `Wait`, `Done` y `Terminate(gracia)`. En Unix se envía `SIGTERM` (no `SIGINT`) al grupo, porque `SIGINT` en Claude Code cancela la operación en curso sin cerrar. Al terminar el hijo se cierra lo que quede de su grupo (Unix) o de su job object (Windows).
- **Pendiente para la semana 4:** con su propio grupo de procesos, el hijo no es el grupo en primer plano de la terminal. El lanzador tendrá que cederle la terminal (Unix) y revisar `CTRL_C` en la consola (Windows) antes de abrir un Claude interactivo.
- **Windows:** el hijo entra en el job object justo después de arrancar; `os/exec` no permite arrancarlo suspendido, así que un proceso que lance en ese instante quedaría fuera.
- **Sandbox, según la documentación de Claude Code:** en macOS funciona sin instalar nada; en Linux y WSL2 necesita `bwrap` y `socat`; en Windows nativo no existe (solo dentro de WSL2). `doctor` lo muestra como OK o AVISO, nunca como error. No se distingue todavía WSL1 de WSL2.
- **CI en Windows:** `TMP` y `TEMP` apuntan al directorio temporal del runner, porque el de por defecto está dentro del perfil y `testenv` lo rechaza.
- **Verificación local:** macOS completo (`go test -race` incluido en `platform`). Linux y Windows solo con `go vet` cruzado y compilación de los seis binarios: Docker no estaba en marcha. Las pruebas exclusivas de Windows (ACL, `PATHEXT`, rutas UNC, job objects) pasaron en la CI.
- `doctor` real en esta Mac: todo en orden, sandbox «Seatbelt, incluido en macOS», sin cambios en `~/.claude` ni en `~/.claude-sdc`.

## Decisiones

Respondidas por Mario el 21 de diciembre de 2026: aprueba las seis propuestas tal como están y hace él el push de la CI.

1. **Dependencia `golang.org/x/sys`.** Ya está en `go.mod` como indirecta (la trae `modernc.org/sqlite`). Para las ACL de Windows y los grupos de procesos hay que usarla directamente. Propongo aceptarla.
2. **Almacén de secretos** (Keychain, Secret Service, Credential Manager). Nada lo usa hasta que haya credenciales que guardar, y cada implementación pide otra dependencia o llamadas a herramientas del sistema. Propongo dejarlo fuera de la semana 2 y decidirlo cuando exista el primer secreto que guardar.
3. **Control de procesos ahora o en la semana 4.** Es parte de `platform` y se puede probar sin Claude, pero solo lo usará el lanzador. Propongo hacerlo ahora para que la CI de Windows lo cubra antes de la semana 4.
4. **Mayúsculas en macOS.** APFS no distingue mayúsculas por defecto, pero un volumen puede hacerlo. Propongo comparar sin mayúsculas en macOS y Windows siempre, que es lo más estricto contra duplicados en `CFG-005`.
5. **Push para la CI.** La CI solo se comprueba de verdad en GitHub. ¿Haces tú el push al terminar la tarea 7, o me pides el commit y el push?
6. **Arquitecturas.** La especificación pone Windows ARM64 «sujeto a validación». Propongo solo compilarlo en la CI, sin ejecutar pruebas en ARM64.
