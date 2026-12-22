# Plan de la semana 4: Claude Adapter e instancias

Propuesto y aprobado por Mario el 21 de diciembre de 2026.

## Contexto

`client-ai` ya identifica el repositorio y calcula su política, pero todavía no abre Claude Code. Esta semana añade `client-ai start` y cierra el Foundation MVP (`especificacion.md` §«Foundation MVP»). Las prácticas que se toman de gentle-ai están en `docs/practicas-gentle-ai.md`.

**Qué entra:** `client-ai start`, la traducción de la política a la configuración de Claude Code, el lanzador interactivo, los hooks, el registro de sesiones y auditoría, el resumen entre sesiones, `AVI-305` y la confirmación de `ID-201`.

**Qué no entra:**

- `--task`, clasificación y subagentes por rol (semanas 5 y 6).
- Memoria con búsqueda y candidatas (semana 7). Solo se guarda y se carga el último resumen.
- `session list` y `session show`: no forman parte del Foundation MVP.
- Pruebas de evasión y endurecimiento (semana 10).

No hacen falta dependencias nuevas.

## Lo que verá el usuario

```
$ client-ai start [--model haiku|sonnet|opus]
Proyecto   my-app (personal)
Instancia  personal
Modelo     sonnet
Política   3f9a1c… (detalle: client-ai config show)
Resumen    se carga el de la sesión anterior
```

Después se abre Claude Code en la raíz del repositorio. Los avisos aparecen antes de abrirlo. `--model` es una preferencia de la tarea: si la política no lo permite, se ajusta con `AVI-302`.

`start` se detiene, sin abrir nada, si hay un error `CFG`, `POL` o `ID`; si la instancia del ámbito falta, no tiene sesión iniciada o informa otro directorio; o si la versión de Claude Code es anterior a la mínima. Nunca prueba con la otra instancia. Necesita una terminal interactiva.

Ante `ID-201`, muestra ambos remotes y pregunta. El «sí» vale solo para esa sesión, queda en la auditoría y no cambia el registro. `ID-203` nunca se puede confirmar.

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Traductor | `internal/claude/settings.go` | De la política efectiva a settings. Función pura |
| Lectura del repositorio | `internal/claude/repo.go` | Compara `.claude/settings.json` y `settings.local.json` con la política; da `AVI-305` |
| Entorno y argumentos | `internal/claude/claude.go`, `settings.go` | Limpieza de variables y argumentos de `claude` |
| Decisiones de los hooks | `internal/claude/hooks.go` | Hosts, modelos y versión mínima |
| Proceso interactivo | `internal/platform` | Comparte la terminal con Claude Code |
| Sesiones | `internal/session`, `internal/storage` | Registro, resumen y auditoría |
| Comandos | `internal/cli/start.go`, `hook.go` | `start` y `hook`, este último oculto |

### Argumentos y entorno

```
claude --setting-sources project,local --settings <archivo> --model <modelo> --strict-mcp-config
```

- **Ajustes personales:** no se cargan (decidido por Mario). Los del repositorio se conservan.
- **Archivo de settings:** `~/.client-ai/cache/sessions/<id>.json`, privado. Se borra al cerrar.
- **Entorno:** además de fijar `CLAUDE_CONFIG_DIR`, se quitan las variables heredadas `ANTHROPIC_*` y `CLAUDE*`. Una clave o un token exportado en la terminal haría que la sesión usara otra cuenta. `doctor` aplicará la misma limpieza.

### Traducción de la política

Claude Code suma las reglas de todos los archivos y evalúa `deny`, `ask` y `allow`, en ese orden. Por eso cada límite se expresa con `deny` o `ask`: un `allow` del repositorio no lo anula.

| Política | Configuración de Claude Code |
| --- | --- |
| `permissions.read`, `write` | Reglas de `Read`, `Edit` y `Write`; lectura y escritura bloqueadas fuera del repositorio |
| `permissions.execute` | Regla para `Bash`, `PowerShell` y `Monitor` |
| `permissions.infrastructure` | Regla para `WebFetch`, `WebSearch` y una lista de comandos: `ssh`, `scp`, `rsync`, `docker`, `kubectl`, `terraform` y similares |
| `commands.deny` | `deny` de `Bash` y `PowerShell` |
| `workspace.additional_directories` | Lectura y escritura del sandbox, solo para comandos |
| `network.allowed_hosts` | Dominios del sandbox en modo estricto, y el hook `PreToolUse` para `WebFetch` |
| `models.allowed` | `availableModels`, más los hooks `PreModelSwitch` y `PreToolUse` para los subagentes |
| `mcp.allowed_servers` | Ningún servidor esta semana (decisión 3) |
| Reglas fijas | `bypassPermissions` y modo automático desactivados; `deny` de secretos, de `~/.client-ai` y del directorio de la otra instancia |

- **Sandbox:** donde existe se activa, sin reintentos fuera de él, y Claude Code no arranca si falla. Donde no existe, `execute: allow` pasa a `ask`, como pide la especificación.
- **`execute: ask`:** pregunta en cada comando, incluso en los de solo lectura, y «no volver a preguntar» no tiene efecto. Quien quiera menos preguntas en un repositorio personal define `execute: allow` en su perfil, y los comandos corren dentro del sandbox.
- **Límites conocidos:** una lista de comandos no reconoce toda operación de infraestructura o producción: un script puede ocultarla. La protección real son el sandbox, la falta de credenciales y la aprobación humana. Los hooks y plugins del propio repositorio corren fuera del sandbox; se conservan y se avisan con `AVI-305`.

### Hooks

Todos ejecutan `client-ai hook <evento>` con argumentos separados, sin shell. El identificador de sesión de `client-ai` va como argumento, porque `/clear` cambia el de Claude Code.

| Hook | Función | Si falla |
| --- | --- | --- |
| `SessionStart` | Añade política, convenciones y último resumen | La sesión sigue, con aviso |
| `PreToolUse` | Comprueba hosts de `WebFetch` y modelos de subagentes | Bloquea |
| `PreModelSwitch` | Rechaza modelos no permitidos | Bloquea |
| `Stop` | Actualiza el resumen después de cada respuesta | La sesión sigue |

No se usa `SessionEnd`: tiene 1,5 segundos por defecto y también se dispara con `/clear`. `start` cierra el registro cuando termina el proceso.

### Resumen de la sesión

Contiene el último mensaje de Claude, la rama, los commits nuevos y los archivos modificados. No gasta tokens y no depende de que Claude obedezca una instrucción. Si la terminal se cierra de golpe, queda el de la última respuesta.

Se guarda como Markdown en la carpeta de memoria del proyecto, sin secretos reconocibles y con tamaño limitado. La conversación completa no se guarda. La sesión siguiente lo recibe marcado como contexto, no como instrucciones, y solo si coinciden proyecto y ámbito.

### Proceso y terminal

Claude Code se ejecuta en el mismo grupo de procesos que `client-ai`, así que recibe el teclado, `Ctrl+C` y `Ctrl+Z` con normalidad. `client-ai` captura `Ctrl+C` sin cerrarse y reenvía la orden de terminar. Es más simple que ceder la terminal a otro grupo, como se anotó en la semana 2. A cambio, en Unix no se cierran los procesos que Claude Code deje abiertos. En Windows se conserva el job object.

### Base de datos

La migración `0002` crea `sessions` y `audit_events`. Cada fila lleva su ámbito. La auditoría solo admite añadir y guarda el hash de la política, los avisos y la confirmación de `ID-201`.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `go vet` para Linux y Windows.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Marcar el plan como aprobado; anotar las decisiones en `context.md`; actualizar «Fase actual» en `CLAUDE.md` | Solo cambian archivos Markdown | Sí |
| 1 | Comprobar los supuestos con Claude Code real (sección siguiente) | Cada supuesto queda como confirmado o falso, con su salida. Si uno falla, se corrige este plan antes de seguir | Sí |
| 2 | Limpieza del entorno | Tabla: ninguna variable `ANTHROPIC_*` o `CLAUDE*` heredada llega al Claude falso, en ninguna instancia | Sí |
| 3 | Traductor de la política | Tabla por clave y valor; ninguna política produce `bypassPermissions`; con y sin sandbox | Sí |
| 4 | `AVI-305` | Repositorios con permisos, modelos, hooks, plugins o exclusiones del sandbox más amplios; un JSON ilegible detiene el inicio | Sí |
| 5 | Migración `0002` y paquete `session` | Migrar conserva los datos; la auditoría rechaza cambios y borrados; un proyecto no lee el resumen de otro | Sí |
| 6 | Hooks | Entradas de ejemplo por evento; una entrada ilegible bloquea en `PreToolUse` y `PreModelSwitch`, y no en los demás | Sí |
| 7 | Proceso interactivo | Con el Claude falso: `Ctrl+C` no cierra `client-ai`, la orden de terminar se reenvía y se conserva el código de salida | Sí |
| 8 | `start` | Con HOME temporal: cada ámbito abre su instancia; si la suya falla, no se ejecuta la otra; `ID-201` con sí, con no y sin terminal | Sí |
| 9 | Recorrido completo | Dos sesiones seguidas: la segunda recibe el resumen de la primera; el repositorio y los directorios de las instancias no cambian | Sí |
| 10 | Cierre | CI en verde en los tres tras el push de Mario; con su permiso, una sesión real en cada instancia | Sí |

En la sesión real, Claude Code escribirá en el directorio de su instancia (historial y estado), como siempre. Lo que se comprueba es que `client-ai` no escribe allí y que los settings no cambian.

## Cierre (22 de diciembre de 2026)

La CI (ejecución 6, commit `0156e72`) pasó en verde: pruebas en macOS, Linux y Windows, y compilación de los seis binarios.

- **Sesiones reales:** dos en cada instancia, con Claude Code 2.1.355. Cada ámbito abrió la suya, y las cuatro terminaron con código 0 y con su inicio y su cierre en la auditoría.
- **Sin efectos fuera de `~/.client-ai`:** el `settings.json` de las dos instancias no cambió y no quedaron archivos temporales de sesión.
- **Correcciones durante el cierre:** una prueba usaba una ruta sin unidad, que en Windows no es absoluta. Además, `workspace.additional_directories` aceptaba la raíz de una unidad de Windows, como `D:\`; ahora da `CFG-003`.

## Supuestos comprobados

Leídos en la documentación y comprobados el 21 de diciembre de 2026 con Claude Code 2.1.354 en macOS:

| # | Supuesto | Resultado |
| --- | --- | --- |
| 1 | `--setting-sources project,local` excluye los settings, hooks, skills y agentes personales | Confirmado. Que también excluya el `CLAUDE.md` personal solo consta en la documentación: ninguna de las dos instancias tiene uno, así que la sesión real no pudo comprobarlo |
| 2 | Las reglas de `--settings` se suman a las del repositorio, y `ask` gana a su `allow` | Confirmado, incluso con comandos de solo lectura |
| 3 | Un repositorio puede ampliar `availableModels`; los hooks lo impiden | Confirmado. También lo aprovecha el `model` de un archivo de agente, que el hook no ve |
| 4 | Un hook que falla bloquea con `onFailure: "block"` | Confirmado, también si el programa no existe |
| 5 | `disableAllHooks: true` del repositorio no apaga nuestros hooks si fijamos `false` | Confirmado |
| 6 | `--strict-mcp-config` no carga ningún servidor | Confirmado. Los conectores se desactivan con `disableClaudeAiConnectors`, según la documentación |
| 7 | `Stop` entrega el último mensaje; `SessionStart` admite 10.000 caracteres | Confirmado: 9.000 llegan enteros; 12.000 se reemplazan por una vista previa |

Lo que apareció al comprobarlos y cómo se resolvió:

- **El repositorio puede cambiar la cuenta, el servidor o el modelo** con `env`, `apiKeyHelper` y claves similares, o `modelOverrides`. La sesión anula esas claves y se avisa con `AVI-305`.
- **Si el repositorio amplía los modelos,** cada subagente debe indicar el suyo y los workflows quedan desactivados.
- **Los comandos nunca son más libres que los archivos.** Si `read` o `write` es `ask`, los comandos también preguntan; si `read` es `deny`, no se ejecutan; si `write` es `deny`, el sandbox deja el repositorio en solo lectura.
- **Con el binario compilado y Claude Code real:** la segunda sesión recibió el resumen de la primera; se bloquearon un modelo y un host no permitidos, la salida de red de `curl`, y la escritura fuera del repositorio, en `.git/hooks` y en `.claude/settings.json`; no quedaron archivos de sesión.

Límites que quedan:

- **Cachés de herramientas.** Los comandos no llegan a la carpeta personal, así que `go build` y herramientas parecidas pueden fallar. Mario aprobó `policy.workspace.additional_directories`, vacía por defecto, para abrir las cachés necesarias. Comprobado: se abren las indicadas y las carpetas vecinas siguen cerradas.
- **Hooks del repositorio.** Un hook `PermissionRequest` puede aprobar un `ask` por el usuario, aunque no un `deny`. `AVI-305` lo advierte.
- **Credenciales heredadas.** Las variables que no son de Claude Code, como un token de GitHub, llegan a la sesión. Candidata para la semana 10.
- **Cierres bruscos.** Si `client-ai` muere sin poder limpiar, sus dos archivos privados quedan en `cache/sessions`.
- **Sin comprobar:** los comandos de Git dentro del sandbox en un worktree enlazado, y el sandbox en Linux.

**Método, tomado de gentle-ai:** Claude Code real contra un servidor local que simula el modelo, con HOME y configuración temporales. No usa cuentas, no gasta tokens y no toca tus instancias. Se hace a mano en esta Mac; las pruebas automáticas siguen usando el Claude falso.

## Decisiones

Ya decidido por Mario el 21 de diciembre de 2026: los ajustes personales de cada instancia no se cargan.

Aprobadas con este plan:

1. **Contenido del resumen.** Propongo el último mensaje más los datos de Git. La alternativa es pedir a Claude un resumen estructurado: sería más completo, pero gasta tokens y puede faltar si la sesión se corta.
2. **Versión de Claude Code.** Propongo exigir 2.1.354 como mínimo, la que tienes instalada, y aceptar las posteriores. Exigir una versión exacta obligaría a actualizar `client-ai` con cada versión de Claude Code.
3. **Servidores MCP.** Propongo no cargar ninguno esta semana y avisar si la política permite alguno. La política solo guarda nombres, y un repositorio podría definir otro programa con un nombre permitido. Falta decidir dónde se guarda la definición autorizada.
4. **Prueba con Claude Code real.** `CLAUDE.md` pide un ejecutable falso en las pruebas. Propongo permitir el real solo en la comprobación manual de la tarea 1, con HOME temporal y modelo simulado.
