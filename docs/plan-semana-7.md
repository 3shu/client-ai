# Plan de la semana 7: Memoria

Aprobado por Mario el 22 de diciembre de 2026, con todas sus decisiones.

## Contexto

Hoy cada proyecto guarda solo el resumen de su última sesión, y la siguiente lo reemplaza: una decisión tomada hace tres sesiones se pierde. Esta semana Claude propone lo que vale la pena recordar, una persona lo aprueba y las sesiones siguientes del mismo proyecto lo recuperan (`especificacion.md` §«Memoria»).

**Qué entra:** candidatas propuestas durante el trabajo, aprobación, búsqueda con FTS5, carga en las sesiones y los comandos `memory`.

**Qué no entra:**

- Memoria compartida entre proyectos de una organización. `memory.share_between_projects` sigue sin efecto.
- Tareas que se retoman (semana 8). El estado del trabajo sigue en el resumen de sesión.
- Backups, retención y sincronización.
- Un servidor MCP para que Claude busque por su cuenta (enfoque B).

No hacen falta dependencias nuevas.

## Lo que verá el usuario

Claude termina una respuesta con una línea como esta:

```
Memoria (decisión): las fechas se guardan en UTC, porque los servidores están en dos zonas.
```

Al empezar y al cerrar una sesión:

```
Memoria    4 confirmadas; 2 por aprobar (client-ai memory consolidate)
```

```
$ client-ai memory consolidate
my-app (personal): 2 por aprobar

#12 decisión · propuesta por Claude el 2026-12-22
    Las fechas se guardan en UTC, porque los servidores están en dos zonas.
    Reemplaza a #7: Las fechas se guardan en hora local.
[a]probar, [r]echazar, [s]altar:
```

| Comando | Qué hace |
| --- | --- |
| `memory search [texto]` | Busca en el proyecto actual; sin texto, muestra todas. Solo lee |
| `memory add --type decision "…"` | Guarda una memoria ya confirmada. `--replaces 7` reemplaza otra |
| `memory consolidate` | Recorre las candidatas una por una |
| `memory remove <id>` | Muestra una memoria y, si se confirma, la borra. No está en la especificación: sin él no se podría quitar una equivocada |

Todos identifican el repositorio de la carpeta actual, como `start`. Los tres que escriben exigen una terminal interactiva.

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Reconocer propuestas y preparar la búsqueda | `internal/memory` | Funciones puras sobre texto |
| Tabla, búsqueda y cambios de estado | `internal/storage` | Migración `0004` |
| Guardar y entregar | `internal/cli/hook.go`, `hook_agents.go` | Hooks `Stop`, `SessionStart` y `UserPromptSubmit`, que ya existen |
| Comandos | `internal/cli/memory.go` | Los cuatro de arriba |
| Límites de la sesión | `internal/claude` | Memoria automática desactivada y `client-ai memory` denegado al agente |

### Tipos

| Tipo | Contenido |
| --- | --- |
| `regla` | Cómo se trabaja en este proyecto |
| `decisión` | Qué se eligió y por qué |
| `arquitectura` | Cómo está hecho algo que costó averiguar; incluye los hallazgos |

El cuarto tipo de la especificación, estado de trabajo, ya lo cubre el resumen de sesión. Los tres necesitan aprobación, también `arquitectura`: un solo camino, y nada escrito por el agente llega a otra sesión sin que alguien lo lea.

### Proponer (`Stop`)

- `SessionStart` explica a Claude el formato y cuándo usarlo: solo lo que serviría en otra sesión y no se deduce del código, de Git ni de `CLAUDE.md`. Nunca secretos ni el progreso de la tarea.
- Se reconocen las líneas que empiezan por `Memoria (tipo):`, fuera de los bloques de código. `Memoria (decisión, reemplaza 7): …` propone sustituir otra.
- Hasta 5 por respuesta y 500 bytes cada una; lo que sobra se recorta y se ve así al aprobar.
- Si el texto contiene un secreto reconocible, la propuesta se descarta entera y se avisa. Ocultar solo el secreto dejaría una memoria inútil.
- Una propuesta igual a otra candidata, confirmada o rechazada se ignora. Así no vuelve a preguntarse lo que ya se rechazó.
- El resumen se guarda primero, sin las líneas de propuestas: si no, una candidata llegaría sin aprobar a la sesión siguiente. Un fallo de la memoria no lo impide ni detiene la sesión.

### Recuperar

| Momento | Qué se entrega |
| --- | --- |
| `SessionStart`, también tras `/clear` o al compactar | Las reglas confirmadas, hasta 1500 bytes, las más recientes primero. Ese espacio se resta del resumen |
| `UserPromptSubmit` | Hasta 5 memorias confirmadas que coincidan con el mensaje, por relevancia y después por fecha |

- La búsqueda ignora mayúsculas, tildes y plurales simples, y descarta las palabras muy cortas o muy comunes.
- Cada memoria lleva su número, tipo y fecha. Van marcadas como contexto del proyecto: no conceden permisos y la política prevalece.
- Las candidatas, rechazadas y reemplazadas nunca se entregan.
- Los avisos de subagentes no son mensajes de la persona y no buscan nada.

### Registro

La migración `0004` crea `memory_entries` (ámbito, proyecto, tipo, texto, estado, origen, sesión, a cuál reemplaza y fechas) y su índice FTS5, que se mantiene con *triggers*.

- **Aislamiento:** toda función de `storage` exige ámbito y proyecto, y filtra por ambos en la misma consulta. No existe una búsqueda global. Un *trigger* impide reemplazar una memoria de otro proyecto o ámbito.
- El ámbito de una candidata se toma de su sesión, como en la auditoría.
- Si un proyecto cambia de ámbito, sus memorias anteriores dejan de verse: no lo acompañan.
- Aprobar una memoria que reemplaza a otra cambia las dos en una sola transacción.
- El texto se guarda en SQLite y no en Markdown, como dice la especificación: son frases cortas y así hay una sola fuente. No se crea la tabla `decisions`, porque una decisión es un tipo de memoria.

### Que el agente no se apruebe a sí mismo

El sandbox ya le impide escribir en `~/.client-ai`. Además, los comandos que escriben exigen una terminal y la sesión deniega `client-ai memory`. En Windows no hay sandbox y cada comando pide aprobación.

### Memoria automática de Claude Code

Está activa por defecto y escribe notas en la carpeta de la instancia sin que nadie las apruebe. Se propone desactivarla en las sesiones de `client-ai` con `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`. Las sesiones abiertas con `claude` o `claude-sdc` no cambian, y sus notas no se borran, pero tampoco se cargan en las de `client-ai`.

## Supuestos comprobados (tarea 1)

Comprobados el 22 de diciembre de 2026 con Claude Code 2.1.356 en macOS y el método de las semanas anteriores: Claude Code real, HOME temporal y modelo simulado.

| # | Supuesto | Resultado |
| --- | --- | --- |
| 1 | `last_assistant_message` trae completa la última respuesta, con varias líneas y después de usar herramientas | Confirmado. El texto anterior a una herramienta no llega: a Claude se le pide proponer en su respuesta final |
| 2 | `CLAUDE_CODE_DISABLE_AUTO_MEMORY` funciona desde `env` de `--settings` y gana a la del repositorio | Confirmado, con el repositorio pidiendo `0` y `autoMemoryEnabled: true` |
| 3 | El contexto de `UserPromptSubmit` llega también con el primer mensaje | Confirmado con `-p`; con `--task` se repite en la tarea 8 |
| 4 | `SessionStart` vuelve a entregar las reglas después de compactar | Confirmado: se ejecuta con origen `compact` y su contexto llega en la solicitud siguiente |
| 5 | La regla que deniega `client-ai memory` cubre también la ruta absoluta del ejecutable | Confirmado, también con `cd … &&`, `command` y variables delante. **No cubre `sh -c '…'`** |

Por el 5, la regla no basta por sí sola: detrás quedan el sandbox y la exigencia de terminal. Al revisarla se vio que `/dev/null` pasaba por terminal; la tarea 6 lo corrige, también para `start`.

Ya comprobado en macOS: el driver actual incluye FTS5, ignora tildes y ordena por relevancia. Linux y Windows se comprueban en la CI.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `go vet` para Linux y Windows.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Marcar el plan como aprobado; actualizar `CLAUDE.md` y `context.md` | Solo cambian archivos Markdown | Sí |
| 1 | Comprobar los cinco supuestos | Cada uno queda confirmado o falso, con su salida, y se corrige este plan antes de seguir | Sí |
| 2 | Reconocer propuestas y preparar la búsqueda | Tabla: tipos con y sin tilde, bloque de código, reemplazo, exceso de líneas y de tamaño, secreto, texto con comillas y operadores de FTS5 | Sí |
| 3 | Migración `0004` y almacenamiento | Migrar conserva los datos; dos ámbitos y dos proyectos con el mismo texto nunca se ven entre sí; el índice sigue a cada cambio; una rechazada no vuelve | Sí |
| 4 | Hook `Stop` | Guarda candidatas; si falla la base de datos, el resumen se guarda igual | Sí |
| 5 | Hooks `SessionStart` y `UserPromptSubmit` | Solo llegan confirmadas; se respeta el tamaño; un fallo no quita la política ni la estrategia | Sí |
| 6 | Comandos `memory` | Aprobar, rechazar, saltar, reemplazar y borrar; sin terminal, los que escriben no hacen nada | Sí |
| 7 | Memoria automática desactivada, `client-ai memory` denegado y líneas de `start` | Un repositorio que define la misma variable no cambia el resultado | Sí |
| 8 | Recorrido completo con el modelo simulado | Una decisión propuesta en una sesión, aprobada, llega a la siguiente; una candidata no llega; otro proyecto y otro ámbito no la reciben; repositorio e instancias intactos | Sí |
| 9 | Cierre | CI en verde en los tres tras el push de Mario; con su permiso, una sesión real en cada instancia | Sí |

## Recorrido completo (tarea 8)

El 22 de diciembre de 2026, con el binario compilado, Claude Code 2.1.356 en un pseudoterminal y el modelo simulado:

- Una sesión con `--task` propuso una decisión y una regla. La siguiente no recibió ninguna; tras aprobarlas con `memory consolidate`, la tercera recibió las dos: la regla al empezar y la decisión con el primer mensaje.
- Otro proyecto de la misma organización y uno personal no las recibieron, y cada uno abrió su instancia.
- El repositorio pedía activar la memoria automática (`AVI-305`) y siguió desactivada. Los repositorios quedaron sin cambios y sin archivos de sesión.
- `memory add` y `start` con `/dev/null` como entrada se rechazan.
- **Corrección durante la revisión:** el resumen repetía las propuestas sin aprobar. Ahora se quitan de él.

## Cierre (22 de diciembre de 2026)

La CI del commit `0b27bec` pasó en verde en macOS, Linux y Windows el 22 de diciembre de 2026.

- **Sesiones reales en la instancia personal:** dos, con Claude Code 2.1.356. Terminaron con código 0 y no quedaron archivos temporales de sesión. Mario recorrió la propuesta, la aprobación, el rechazo, el reemplazo y la recuperación en la segunda sesión, y todo salió como se esperaba.
- **Sesión real en la instancia de trabajo:** una, terminada con código 0. La regla de ejemplo que propuso Claude quedó en el ámbito de trabajo y se rechazó; no pasó al personal.
- **Sin efectos en las instancias:** el `settings.json` de ninguna de las dos cambió, y las tres sesiones tienen su inicio y su cierre en la auditoría.
- **Sin comprobar en una sesión real:** que las reglas vuelvan tras compactar, comprobado solo con el modelo simulado, y la recuperación en la instancia de trabajo, donde no se aprobó ninguna memoria.

## Decisiones

1. **Enfoque A**, con los hooks actuales. Elegido por Mario el 22 de diciembre de 2026. Se descartó B, un servidor MCP propio: permite proponer en cualquier momento y que Claude busque con sus palabras, pero abre una excepción en el bloqueo de MCP. También se descartó que Claude ejecute `client-ai memory add`, porque obligaría a abrirle `~/.client-ai`.

Aprobadas con este plan, el mismo día:

2. **La memoria automática de Claude Code se desactiva** en las sesiones de `client-ai`.
3. **Toda memoria propuesta por Claude necesita aprobación,** también las de arquitectura.
4. **Solo memoria por proyecto.** La compartida entre proyectos de una organización queda para cuando haga falta.
5. **Se añade `memory remove`,** que borra de verdad.
6. **Los textos se guardan en SQLite,** sin archivos Markdown ni tabla `decisions`.

## Límites conocidos

- Solo se leen las propuestas de la última respuesta de cada turno. Si se interrumpe con `Esc`, se pierden las de ese turno.
- La búsqueda compara palabras, no significados: «fecha» no encuentra «zona horaria».
- Una memoria puede entregarse varias veces en una sesión si coincide con varios mensajes.
- Claude decide qué proponer. `client-ai` controla qué se conserva y quién lo recibe, no la calidad de la propuesta.
- El resumen de la última sesión se sigue entregando sin aprobación, como desde la semana 4, salvo las líneas de propuestas.
- Un texto como `token: caducidad` parece un secreto y la propuesta se descarta con un aviso.
- De un mensaje muy largo solo se buscan las primeras 64 palabras distintas.
