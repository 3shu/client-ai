# Plan del shell propio (client-shell)

Aprobado por Mario el 23 de diciembre de 2026, con todas sus decisiones. Se hizo en la rama `client-shell`, entre las semanas 8 y 9. Cerrado el 24 de diciembre de 2026, con el flujo de tareas pendiente en la instancia de trabajo (sección «Cierre»).

## Contexto

`client-ai start` abre la interfaz de Claude Code. Mario quiere trabajar dentro de `client-ai`, como en Gentle Shell: configurar una vez, ver el estado del proyecto a la derecha y conversar en un cuadro propio, con Claude Code por debajo. Lo usarán Mario y quizá unas cuatro personas de SDC.

**Qué entra:** conversación, permisos, preguntas de Claude, interrumpir, tareas, panel de estado, configuración inicial guiada e idioma: inglés por defecto y español si se elige.

**Qué no entra:**

- Diffs con color, `@archivo` y pegar imágenes: después de la primera versión.
- Skills y revisión (semana 9). El panel no las muestra hasta que existan.
- Cambios en `client-ai start`: se conserva y es la salida si el shell falla.

## Lo que verá el usuario

```
  CLIENT SHELL                          ┌─ Estado ───────────────┐
                                        │ ~/src/my-app           │
  > corrige la prueba de X              │ Rama     main          │
  ● Leyendo workflow.go                 │ Ámbito   personal      │
  ● go test ./...  ✓                    │ Modelo   sonnet        │
                                        │ Tarea    #3 · alto     │
  ┌ Permiso ─────────────────┐          │ Cambios  2 archivos    │
  │ docker ps   [s] sí [n] no│          │ Contexto ▰▰▱▱▱ 34 %    │
  └──────────────────────────┘          │ Memoria  4 reglas      │
┌───────────────────────────────────┐   │ Agentes  1 de 2        │
│ escribe, o / para comandos        │   └────────────────────────┘
└───────────────────────────────────┘
```

| Acción | Resultado |
| --- | --- |
| `client-ai` en un repositorio registrado | Abre el shell |
| `client-ai` sin configuración | Hace las preguntas iniciales y abre el shell |
| `client-ai` en un repositorio sin registrar | Pregunta su ámbito, lo registra y abre el shell |
| `client-ai` sin terminal interactiva | Muestra la ayuda, como hoy |
| `Esc` | Interrumpe la respuesta; la conversación sigue |
| `/tarea <texto>`, `/tareas`, `/retomar <n>` | Crea, lista y retoma tareas |
| `/ayuda`, `/salir` | Ayuda y cierre |

En una terminal estrecha el panel se oculta. Al salir se ofrece verificar la tarea, igual que con `start`.

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Preparar y cerrar una sesión | `internal/cli/start.go` | Se separa de `runStart` para que `start` y el shell compartan política, instancia, auditoría y tareas |
| Conversación | `internal/claude` | Lanza `claude -p` con entrada y salida `stream-json` y convierte cada línea en un evento |
| Permisos y preguntas | `internal/claude` | Servidor MCP mínimo dentro del propio proceso, con la biblioteca estándar |
| Pantalla | `internal/shell` | Bubble Tea. No decide permisos: solo muestra y devuelve la respuesta |

### Permisos

La política no cambia: `deny` se deniega sin preguntar, y solo llega a la pantalla lo que hoy preguntaría Claude Code.

- La herramienta se pasa con `--permission-prompt-tool`. Escucha solo en `127.0.0.1`, en un puerto libre y con un token aleatorio por sesión, guardado en el archivo privado de la sesión, que el agente no puede leer.
- `mcp__*` sigue denegado: Claude no ve la herramienta ni puede llamarla. La excepción aprobada se limita a cargar ese servidor.
- Las respuestas son «sí» o «no». Desde el 24 de diciembre de 2026, el «sí» a un comando de terminal vale para siempre en ese repositorio y «una vez» lo aprueba solo entonces; lo demás se aprueba para esa vez. Si el shell se cierra o falla, no se aprueba nada.
- La respuesta exige una tecla explícita; Enter no aprueba, y lo escrito antes de aparecer la pregunta no cuenta.
- El comando se muestra entero y sin caracteres de control, para que no pueda disfrazarse.

### Interrumpir

Se detiene el proceso y el siguiente mensaje lo reanuda con `--resume` y la misma conversación. Para `client-ai` sigue siendo una sola sesión en la auditoría.

### Panel

| Dato | Origen |
| --- | --- |
| Carpeta, rama y cambios | Git, al terminar cada turno |
| Ámbito, tarea, memoria y agentes | SQLite y la política efectiva |
| Modelo y contexto | Eventos de Claude Code |
| Costo | Estimación de Claude Code; se muestra como tal |

### Configuración inicial

> Cambiado el 24 de diciembre de 2026: cada repositorio nuevo elige su idioma, y los que usan la instancia personal, también su autonomía y sus herramientas. Se guarda en `projects/<id>.yaml`, no en el perfil. Lo que sigue describe la primera versión.

Usa las funciones de `init` y `project add`, y no sobrescribe nada. Pregunta:

1. Idioma, antes que nada: `Use client-ai in Spanish? / ¿Usar client-ai en español?` Sin una elección, inglés. Se pregunta una vez por ámbito, la primera vez que se abre: el personal y el de la empresa pueden usar idiomas distintos. A quien ya tiene configuración se le hace solo esta pregunta.
2. Instancia personal y, si hay, la de la organización.
3. Ámbito de este repositorio.
4. Autonomía de los comandos en repositorios personales: preguntar cada uno, o ejecutarlos sin preguntar dentro del sandbox (recomendado). Solo se ofrece la segunda si hay sandbox.
5. Herramientas que se usan, para abrir sus cachés y sus hosts. Primera versión: Go y Node.

En un ámbito de empresa la autonomía la decide la política de la organización; no se pregunta.

### Idioma

| Qué | Inglés (por defecto) | Español |
| --- | --- | --- |
| Pantalla, preguntas, avisos, errores y ayuda de `client-ai` | Inglés | Español |
| Conversación de Claude y resumen de sesión | Inglés | Español |
| Código, comentarios, documentación, commits, ramas y documentos de tareas | Inglés | **Inglés** |

- **Se elige por ámbito** y se guarda en `preferences.language` (`en` o `es`) de su perfil: `profiles/personal.yaml` o `profiles/<organización>.yaml`. Por defecto pasa de `es` a `en`. Cambia a la vez la interfaz y la conversación.
- **Fuera de un ámbito,** como en `init`, `doctor`, un repositorio sin registrar o un error al leer la configuración, se usa `language` de `config.yaml`. Es la primera respuesta que se da; elegir otro idioma en un ámbito no la cambia.
- La regla de escribir el repositorio en inglés es igual en todos los ámbitos.
- Claude recibe la regla del repositorio en `SessionStart` y en cada rol, también los subagentes. Es una instrucción: `client-ai` no analiza el idioma de lo que se escribe. Si la persona pide otra cosa en la sesión, por ejemplo textos en español para sus usuarios, prevalece.
- Las instrucciones internas para Claude pasan a estar solo en inglés e indican en qué idioma responder. Así no se mantienen dos versiones.
- Las memorias se guardan en el idioma de la conversación, porque no están en el repositorio. Las propuestas se reconocen con las palabras de ambos idiomas, y las ya aprobadas no cambian.
- Los textos se escriben juntos en el código, `i18n.T("English", "Español")`: sin catálogos ni dependencias, y no compila si falta uno. Los códigos (`POL-103`), las claves YAML y los comandos no se traducen; `/tarea` y `/task` funcionan en los dos idiomas.

Los textos en español de `internal/` tienen todos su versión en inglés (tarea 11). Una prueba de `internal/i18n` recorre el código y falla si aparece uno sin ella, o si las dos versiones no reciben los mismos datos.

### Confianza en el repositorio

Con `-p`, Claude Code no muestra su pregunta de confianza, y un repositorio puede traer hooks. Por eso registrarlo desde el shell pide confirmar que se confía en él, y los avisos `AVI-305` se aceptan antes de abrir.

## Supuestos

Comprobados el 23 de diciembre de 2026 con Claude Code 2.1.357 en macOS, HOME temporal y modelo simulado, en una prueba desechable fuera del repositorio:

| # | Supuesto | Resultado |
| --- | --- | --- |
| 1 | Un proceso mantiene una conversación de varios turnos, con el texto en directo | Confirmado |
| 2 | Los hooks funcionan con `-p` | Confirmado para `SessionStart`, `UserPromptSubmit` y `Stop`; falta con los reales de `client-ai` |
| 3 | La herramienta aprueba y deniega un comando con `ask` | Confirmado: el denegado no se ejecuta y Claude recibe el motivo |
| 4 | Funciona con `mcp__*` denegado, y Claude no la ve | Confirmado |
| 5 | `AskUserQuestion` llega a la herramienta y Claude recibe la respuesta | Confirmado |
| 6 | Puede vivir dentro del shell, por HTTP local con token | Confirmado; con un token incorrecto Claude Code no arranca |
| 7 | Una aprobación puede tardar | **Falso por defecto:** falla a los 60 segundos. Se corrige con `timeout` en la entrada del servidor; comprobado con 65 segundos |
| 8 | Se puede interrumpir y retomar la misma conversación | Confirmado con `SIGINT` y `SIGTERM`, también con un comando en marcha, que no queda huérfano |

Comprobados el mismo día en la tarea 1, con el `client-ai` compilado, sus ajustes y hooks reales, y el mismo método:

| # | Supuesto | Resultado |
| --- | --- | --- |
| 9 | Los hooks reales funcionan con `-p` y no repiten contexto ni reinician límites al reanudar | **Falso en parte.** Funcionan: el riesgo, las solicitudes y los subagentes siguen en la misma sesión tras reanudar. Pero `SessionStart` entrega otra vez todo el contexto en cada reanudación |
| 10 | En Windows, terminar el proceso conserva la conversación | Confirmado solo de forma indirecta: con `SIGKILL` en macOS, el corte más brusco, la conversación se reanuda. Falta en Windows |
| 11 | `/compact` y los comandos del repositorio funcionan enviados como mensaje | Confirmado. Tras compactar, el contexto de `client-ai` vuelve a entregarse una vez |
| 12 | Los eventos permiten calcular el contexto usado y distinguir a los subagentes | Confirmado: cada respuesta trae sus tokens, el resultado trae `contextWindow` y los mensajes de un subagente llevan `parent_tool_use_id` |

Cómo cambia el diseño:

- **Reanudar tras interrumpir** (supuesto 9). El shell marca en el estado de la sesión que la conversación ya recibió el contexto, y `SessionStart` no lo repite si su origen es `resume`. No basta con el origen: con `start`, `/resume` puede abrir una conversación antigua, y esa sí debe recibir la política vigente. Tras compactar se entrega siempre.
- **Cuándo se puede reanudar** (comprobado en la tarea 4). La conversación existe, y ya guarda el contexto, desde el evento `init`. Si se interrumpe antes, el mensaje siguiente la empieza de nuevo con el mismo identificador, y el mensaje interrumpido se pierde.
- **Con un proxy** (comprobado en la tarea 5). Si `HTTP_PROXY` está definido, Claude Code envía al proxy las solicitudes de permiso y su token. Los ajustes de la sesión añaden `127.0.0.1` a `NO_PROXY`, y prevalecen también sobre un proxy definido por el repositorio.
- **Turnos sin mensaje de la persona.** Cuando termina un subagente en segundo plano, Claude sigue por su cuenta. El shell muestra esos turnos y no supone una respuesta por mensaje.
- **Interrumpir detiene también a los subagentes en marcha,** porque se detiene el proceso. El shell avisa si hay alguno.
- **Aprobar** (tarea 6). La tecla cuenta solo cuando el teclado lleva 0,7 segundos quieto desde que apareció la solicitud, y solo si se llegó al final de su texto. Lo que se teclea antes sigue en el cuadro. Los caracteres de control e invisibles se muestran como `\x1b` o `\u202e`.
- **Bubble Tea** (tarea 6). Se usan las últimas versiones que admiten Go 1.25: Bubble Tea 2.0.9, Bubbles 2.2.1 y Lip Gloss 2.0.6. Las posteriores exigen Go 1.26.
- **Tareas** (tarea 7). Una sesión tiene una sola tarea, así que `/tarea` y `/retomar` cierran la sesión actual, ofrecen verificar su tarea y abren otra conversación, con su modelo y su política. Antes de cerrar se comprueba que la tarea sea válida, y no se cambia mientras Claude trabaja.
- **Panel** (tarea 7). Se muestra desde 92 columnas, para dejar 60 a la conversación. También se actualiza cuando termina una herramienta si se lanzó algún subagente. La memoria muestra las aprobadas y las que faltan por revisar.
- **Costo** (tarea 7). Claude Code da un total acumulado y, según su documentación, lo recupera al reanudar si el proceso terminó con normalidad. Si el total baja, el shell suma el anterior.
- **Configuración inicial** (tarea 8). Se pregunta en texto, antes de abrir la pantalla, y se escribe después de la última respuesta. La primera respuesta de idioma vale para `config.yaml` y para el ámbito de ese repositorio; el otro ámbito se pregunta al abrirlo.
- **Perfiles que ya existen** (tarea 8). Solo se les añade `preferences.language` si falta, y el resto queda igual, con sus comentarios. La autonomía y las herramientas se preguntan al crear el perfil personal y valen para todos los repositorios personales. Sin sandbox no se preguntan.
- **Herramientas** (tarea 8). Go abre las carpetas `GOMODCACHE` y `GOCACHE` y los hosts `proxy.golang.org` y `sum.golang.org`; Node abre `~/.npm` y `registry.npmjs.org`. Los comandos pueden escribir en esas cachés, y lo que dejen puede usarse después fuera del sandbox: la pregunta lo advierte.
- **Registro** (tarea 8). Si el remote es de una organización, no se pregunta el ámbito. Desde un worktree se registra el repositorio principal.
- **Nombre del trabajo** (tarea 12; sustituye al de la tarea 8, que guardaba un solo nombre en `labels`). Un repositorio sin registrar pregunta siempre `personal` o `work` y, si es `work`, siempre el nombre. El de una organización registrada usa su ámbito y su instancia. Cualquier otro es una etiqueta del repositorio (`project.label`), que usa el ámbito y la instancia personales. Antes de confirmar se muestra qué Claude Code se usará.
- **Quitar proyectos** (tarea 12). `client-ai rmp <id>` quita el YAML y su copia en la base, también si la carpeta ya no existe. No toca el repositorio y conserva las sesiones, las tareas y la memoria. `project list` muestra los que no se pueden usar.
- **`AVI-305`** (tarea 8). Se acepta cada vez que se abre `client-ai`, no en cada `/tarea`, salvo que cambie el contenido de esos archivos. `start` no pregunta.
- **Terminal** (tarea 9). El shell se abre solo si la entrada y la salida son una terminal; con `client-ai | cat` o `client-ai < archivo` se muestra la ayuda.
- **Repositorios del otro ámbito** (tarea 10). Se deniega leerlos y editarlos, también a los comandos del sandbox y en las sesiones de `start`.
- **Cerrar la ventana de la terminal** (tarea 10). El shell cierra la sesión como en cualquier otra salida: queda en la auditoría y se borran sus archivos privados.
- **Traducción** (tarea 11). Los errores que estaban solo en inglés tienen ya su versión en español; siguen solo en inglés los que lee Claude y los que genera Cobra. `init` habla inglés, porque se ejecuta antes de que haya un idioma elegido. Las preguntas aceptan las respuestas de los dos idiomas. La auditoría guarda el código de cada aviso y su mensaje tal como se mostró, así que su texto depende del idioma del ámbito.
- **Windows** (supuesto 10) se comprueba en una computadora con Windows antes de repartirlo a quien lo use ahí.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Marcar el plan como aprobado y actualizar `CLAUDE.md`, `context.md`, la especificación y `politicas.md` | Solo cambian archivos Markdown | Sí |
| 1 | Comprobar los supuestos 9 a 12 | Cada uno queda confirmado o falso, y se corrige este plan antes de seguir | Sí |
| 2 | Base del idioma: `i18n`, idioma por ámbito, `language` en `config.yaml` e instrucciones de Claude | Sin elección, inglés; un ámbito en español y otro en inglés no se mezclan; con `es`, conversación en español y regla del repositorio en inglés; memorias de ambos idiomas | Sí |
| 3 | Separar la preparación y el cierre de `runStart` | Las pruebas actuales de `start` pasan sin cambiarlas | Sí |
| 4 | Conversación `stream-json` | Con el Claude falso: turnos, texto parcial, líneas desconocidas, salida inesperada, interrupción, reanudar sin repetir el contexto y turnos sin mensaje | Sí |
| 5 | Herramienta de permisos y preguntas | Sí, no, cierre a medias, token incorrecto, respuesta lenta y varias preguntas | Sí |
| 6 | Pantalla: conversación, cuadro y permisos | Eventos simulados; Enter no aprueba; los caracteres de control no se muestran | Sí |
| 7 | Panel y tareas | Cada dato con su origen; terminal estrecha; crear, retomar y cerrar una tarea | Sí |
| 8 | Configuración inicial y registro del repositorio | Sin configuración, con ella y a medias; cancelar no deja nada escrito; nunca toca las instancias | Sí |
| 9 | `client-ai` sin argumentos abre el shell | Con y sin terminal | Sí |
| 10 | Recorrido completo con el modelo simulado | Dos ámbitos; instancias intactas; ningún dato pasa de uno a otro | Sí |
| 11 | Traducir los comandos actuales, un paquete por vez | La salida en español no cambia; en inglés no queda texto en español | Sí |
| 12 | Cierre | CI en verde en los tres y sesiones reales en ambas instancias, incluida la prueba de la semana 8 que falta en la de trabajo | Sí, con pendientes: ver «Cierre» |

Desde la tarea 9 se abre con `client-ai`; el comando provisional `client-ai shell` ya no existe. Los textos nuevos nacen en los dos idiomas; la tarea 11 solo trata los que ya existen.

## Recorrido completo (tarea 10)

El 24 de diciembre de 2026, con el binario compilado, Claude Code 2.1.357 en un pseudoterminal, HOME temporal y el modelo simulado. Un repositorio personal en español y otro de una organización en inglés, abiertos a la vez desde que no había configuración:

- Funcionaron la configuración inicial, los permisos con sí y con no, las preguntas de Claude, interrumpir y seguir, un subagente, y crear, descartar, retomar y cerrar una tarea con evidencia. Enter no aprobó nada.
- Cada ámbito usó solo su instancia. Ninguna de las 61 solicitudes al modelo contenía datos del otro ámbito, tampoco la memoria aprobada en cada uno, y retomar una tarea del otro se rechazó.
- El `settings.json` y el `CLAUDE.md` de las dos instancias quedaron iguales. No quedaron archivos de sesión ni procesos.
- En los repositorios solo quedaron los archivos creados por los comandos y por Claude y, en el modo sin versionar, el `.gitignore`.

Dos fallos encontrados y corregidos, cada uno con su prueba:

- **Un comando podía leer un repositorio del otro ámbito.** Con `execute: allow`, la opción recomendada, lo hacía sin preguntar; con `ask`, si se aprobaba. Las herramientas de archivos ya lo impedían, pero el sandbox deja leer todo lo que no se deniega. Afectaba también a `start`.
- **Al cerrar la ventana de la terminal** quedaban los archivos privados de la sesión, con el token de permisos, y la sesión sin cerrar en la auditoría.

Límites: solo se cierran los repositorios registrados. Un comando todavía puede leer uno sin registrar, un worktree situado en otra carpeta o un repositorio del otro ámbito que contenga al actual.

## Cierre (24 de diciembre de 2026)

Mario pidió cerrar el shell con la prueba de la instancia de trabajo incompleta, y el mismo día la hizo, salvo las tareas. Lo que sigue sale de la CI, del registro de sesiones de `client-ai` y de lo que contó Mario.

- **CI:** el commit `d99bcfb` pasó en verde en macOS, Linux y Windows, con las seis compilaciones. El anterior, `877eba2`, falló en Windows por una prueba que dependía de la velocidad del equipo; se corrigió la prueba, no el shell.
- **Sesiones reales en la instancia personal:** cuatro terminadas con código 0, con su inicio y su cierre en la auditoría. En dos se envió una solicitud, y `client-ai` la clasificó.
- **Sesiones reales en la instancia de trabajo:** tres terminadas con código 0, con su inicio y su cierre en la auditoría, todas en la instancia `work`. En la última, de ocho minutos, se enviaron cuatro solicitudes y Mario confirmó que todo funcionó. En las dos primeras no se envió ninguna.
- **Encontrado al usarlo:** un repositorio sin configurar ofrecía el nombre de trabajo guardado antes, y no había una forma fácil de quitar proyectos. Se corrigió con el nombre por repositorio y `client-ai rmp <id>`.

**Sin comprobar en una sesión real:**

- En la instancia de trabajo: el flujo de tareas, que ya faltaba en la semana 8. El registro no tiene ninguna tarea de ese ámbito; está probado solo con el modelo simulado. Mario decidió no esperar a esta prueba para cerrar: la hará en su uso diario.
- En la personal, el registro no permite saber si se probaron los permisos y la interrupción. No se crearon tareas desde el shell.
- `workflow verify` con un `test_command`.
- El shell en un equipo con Windows; ahí solo se han ejecutado las pruebas de la CI.

**Antes de repartirlo en SDC:** probar las tareas en la instancia de trabajo y confirmar las condiciones de las cuentas de Anthropic (sección «Riesgos y límites»).

## Decisiones

Tomadas por Mario el 23 de diciembre de 2026:

1. **Opción A, la vía documentada,** con la excepción de MCP para la herramienta de permisos. Se descartaron el protocolo interno del SDK, sin formato documentado para Go; incrustar la interfaz de Claude Code, que es lo que se quiere evitar; y el SDK de TypeScript o Python, que añade otro lenguaje.
2. **El alcance de la primera versión,** conservar `start` y usar Bubble Tea.
3. **Inglés por defecto** y español si se elige al empezar, **por ámbito**: el personal puede tener un idioma distinto al de SDC. Lo que se escribe en el repositorio va siempre en inglés.

Aprobadas con este plan, el mismo día:

4. **Lip Gloss y Bubbles** como dependencias: son del mismo proyecto que Bubble Tea y dan los estilos, el cuadro de texto y el desplazamiento.
5. **`client-ai` sin argumentos abre el shell** en lugar de mostrar la ayuda.
6. **Registrar un repositorio desde el shell** equivale a confiar en él, y se pregunta así.
7. **Este repositorio sigue la misma regla:** el README y los documentos nuevos van en inglés. Los planes ya escritos, incluido este, y los demás documentos en español no se traducen por ahora.

## Riesgos y límites

- **Cuentas.** Anthropic no permite, sin aprobación previa, que productos de terceros ofrezcan el inicio de sesión de claude.ai. `client-ai` usa el Claude Code ya instalado y con sesión de cada persona, pero hay que confirmar si aplica antes de repartirlo en SDC.
- **Actualizaciones.** El formato de los eventos puede crecer: lo desconocido se ignora. Si cambia lo esencial, queda `client-ai start`.
- **Interfaz.** Los menús de Claude Code (`/model`, `/permissions`, `/rewind`) no están disponibles dentro del shell.
