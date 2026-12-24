# Plan de la semana 8: Workflow

Aprobado por Mario el 22 de diciembre de 2026, con todas sus decisiones.

## Contexto

Hoy solo queda el resumen de la última sesión de cada proyecto: si se alternan dos tareas, se pierde el hilo de la primera. Además, `test_command`, `quality.tests_required` y `workflow.required_steps` se validan, pero nada los usa. Esta semana el proceso crece con la tarea, una tarea interrumpida se retoma y ninguna se cierra sin evidencia (`especificacion.md` §«Flujos»).

**Qué entra:** tareas registradas, un documento por tarea, la pregunta de si se versiona, `start --resume`, la guía de flujos y `workflow list`, `verify` y `drop`.

**Qué no entra:**

- Skills, revisión obligatoria, hallazgos y congelar cambios (semana 9). `quality.review_minimum` sigue sin efecto.
- Tareas con varios repositorios (`ID-204`).
- `workflow explore`, `propose`, `plan` y `apply`: esos pasos los da Claude dentro de la sesión.

No hacen falta dependencias nuevas.

## Lo que verá el usuario

La primera vez que se usa `--task` en un proyecto:

```
$ client-ai start --task "Migrar la tabla de sesiones"
Claude puede guardar el avance de cada tarea en .client-ai/work/, dentro de este repositorio.
¿Quieres versionar esos documentos con Git?
  [s] sí: se confirman con el código y los ve quien tenga acceso al repositorio
  [n] no: se quedan en esta computadora y se añade /.client-ai/ al .gitignore
Respuesta [s/n]:
```

La respuesta se guarda y no se vuelve a preguntar en ese proyecto. Después:

```
Tarea      #3; riesgo alto (migración); hasta 4 subagentes
Documentos .client-ai/work/ sin versionar; se añadió /.client-ai/ al .gitignore
```

Al terminar la sesión:

```
Tarea #3   sin verificar
[v]erificar ahora con `go test ./...`, [d]escartar la tarea, Enter para dejarla abierta:
```

| Comando | Qué hace |
| --- | --- |
| `start --task "…"` | Crea una tarea y abre la sesión con ella |
| `start --resume 3` | Retoma la tarea 3. No se combina con `--task` |
| `workflow list` | Tareas abiertas del proyecto, con su rama y su verificación. Solo lee |
| `workflow verify 3` | Ejecuta las pruebas, guarda el resultado y, si pasan, ofrece cerrar la tarea |
| `workflow drop 3` | Descarta la tarea tras confirmarlo. No borra su documento |

`start` sin opciones sigue como hoy y no crea tareas; si hay alguna abierta, lo indica en una línea.

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Guía de flujos, nombre del documento y análisis de `test_command` | `internal/workflow` | Funciones puras |
| Huella del código y `.gitignore` | `internal/workflow` | Lo único que toca el repositorio |
| Guardar la respuesta en `projects/<id>.yaml` | `internal/project` | Añade una línea y conserva el resto |
| Tareas y verificaciones | `internal/storage` | Migración `0005` |
| Comandos | `internal/cli/workflow.go`, `start.go`, `hook.go` | Los de arriba |

### Versionar o no

La respuesta se guarda en `project.artifacts`, que ya existe:

| Valor | Significado |
| --- | --- |
| Sin definir | Todavía no se ha preguntado. Antes equivalía a `repository` |
| `repository` | Se versiona |
| `local` | No se versiona: mismo lugar, con `/.client-ai/` en el `.gitignore` |

`local` cambia de significado. La especificación lo llevaba a `~/.client-ai/work/`, pero el agente no puede leer ni escribir ahí. Así hay una sola ruta en los dos casos y ese directorio sigue cerrado.

- **La pregunta exige `s` o `n`.** Enter la repite, y cancelar no abre la sesión: no hay un valor supuesto.
- **No se pregunta** si `permissions.write` es `deny`: Claude no podría crear el documento.
- **El `.gitignore` se comprueba en cada sesión con tarea,** con `git check-ignore`, porque otra rama puede no tener la línea. Si falta y la respuesta fue «no», se añade y se avisa. No se duplica, y se respetan el contenido y los finales de línea.
- `client-ai` no hace commit: el cambio del `.gitignore` queda para que lo confirme la persona.
- Si el `.gitignore` es un enlace simbólico o no se puede escribir, la sesión no se abre y se explica cómo añadir la línea a mano.
- Si se respondió «no» y ya hay documentos versionados, se avisa y se muestra el `git rm --cached` que hace falta; ignorarlos no basta. Si se respondió «sí» y el repositorio los ignora, también se avisa.
- Para cambiar de opinión se edita `project.artifacts`.

Es la primera vez que `client-ai` escribe en un repositorio. Se limita a esa línea y solo tras la respuesta de la persona.

### El documento

`.client-ai/work/<fecha>-<título corto>.md`, con alcance, decisiones, pasos, evidencia y siguiente paso.

- `client-ai` decide la ruta y Claude lo escribe. Se le pide crearlo **solo si la tarea no se podría retomar con el diff**; una errata no genera documento.
- Se actualiza al completar un paso, no solo al final. Nunca lleva secretos ni memoria privada.
- `client-ai` no lo interpreta: el estado que decide está en SQLite. Al retomar se entrega su ruta, marcado como contexto y no como instrucciones, porque puede haberlo editado otra persona.

### Flujos

`SessionStart` entrega una guía corta y Claude elige el flujo según la tarea, igual que ya valora el riesgo:

| Tipo | Flujo |
| --- | --- |
| Corrección pequeña | Explorar → implementar → verificar |
| Bug complejo | Explorar → diagnosticar → planificar → implementar → verificar |
| Funcionalidad nueva | Explorar → acordar alcance y diseño → implementar por pasos → verificar |
| Refactoring | Explorar → impacto → plan → implementar → regresión |
| Investigación | Explorar → hallazgos → informe |

- **Prueba primero:** si hay un resultado claro y comprobable, una prueba que falle por cada regla pedida, antes de implementar. Si no, se explica por qué y se comprueba de otra forma.
- Los pasos de `workflow.required_steps` se añaden siempre. Son una instrucción: lo único que `client-ai` impone es `verify`, al cerrar.
- `preferences.workflow` admite solo `adaptive`; otro valor pasa a ser `CFG-003`.

### Retomar

`start --resume 3` comprueba que la tarea sea de este proyecto y ámbito y esté abierta. Después:

- Abre con un primer mensaje fijo: retomar la tarea, leer su documento si existe y revisar Git antes de seguir. Incluye el texto original de la tarea.
- `SessionStart` entrega el resumen de **su** última sesión, no el de la última del proyecto.
- Parte del perfil de riesgo que alcanzó, que no baja, y con él elige el modelo. `--model` gana.
- Si la rama actual no es la de la última sesión de la tarea, avisa. No cambia de rama.

### Evidencia

`workflow verify` ejecuta `project.test_command` en la raíz del repositorio y guarda el comando, el código de salida, la duración, el commit y la huella del código. No guarda la salida.

- **La huella** es el árbol de Git con todo lo pendiente, sin `.client-ai/`. No cambia al hacer commit de lo mismo y sí al editar el código. Una verificación vale solo mientras coincida; si no, la tarea vuelve a «sin verificar». Si el código cambia mientras se ejecutan las pruebas, tampoco vale.
- **Una tarea se cierra solo con una verificación válida.** La palabra de Claude no cuenta.
- **Sin `test_command`,** la persona escribe qué comprobó y se guarda como evidencia manual. Con `quality.tests_required: true` eso no basta: hay que definir `test_command`.
- Se ejecuta con argumentos separados, sin shell. Si contiene `&&`, `|`, `;`, `$` o redirecciones, se rechaza y se propone un script.
- Con `permissions.execute: deny` no se ejecuta. Con `ask` o `allow`, lanzarlo la persona es la aprobación.
- `verify` y `drop` exigen una terminal y la sesión deniega `client-ai workflow` al agente, como `client-ai memory`.

### Registro

La migración `0005` crea `tasks` (ámbito, proyecto, texto, estado, perfil, rama, documento y fechas) y `task_checks` (cada verificación), y añade `task_id` a `sessions`.

- Toda función exige ámbito y proyecto, como en la memoria. Un *trigger* impide unir una sesión a una tarea de otro proyecto o ámbito.
- **Se guarda el texto de la tarea,** hasta 8000 bytes. Hasta ahora no se guardaba nunca; sin él, una tarea sin documento no se podría retomar. `--task` ya rechaza los secretos reconocibles.
- El resumen de cada tarea se guarda junto al del proyecto, en `~/.client-ai/memory/…/tasks/<n>.md`.
- No se crean `task_projects` ni `workflow_states`: no hay varios repositorios ni pasos que registrar.

## Supuestos

Comprobados el 22 de diciembre de 2026 con Git 2.55.0 en macOS, en un repositorio temporal:

| # | Supuesto | Resultado |
| --- | --- | --- |
| 1 | La huella se calcula sin escribir en el repositorio | Confirmado, con un índice y una carpeta de objetos temporales. `.git` queda idéntico |
| 2 | La huella es igual antes y después del commit, y cambia solo con el código | Confirmado, con `.client-ai/` versionado y sin versionar |
| 3 | `:(exclude).client-ai` sirve para dejarlo fuera | **Falso:** falla si está ignorado. Se añade todo y se quita del índice temporal |
| 4 | `git check-ignore` detecta la línea en cada copia de trabajo | Confirmado: otro worktree sin la línea aparece como no ignorado. Un archivo ya versionado también, y por eso se comprueba aparte |

Comprobados el mismo día en la tarea 1, con Claude Code 2.1.356 en macOS, HOME temporal y modelo simulado:

| # | Supuesto | Resultado |
| --- | --- | --- |
| 5 | Claude puede crear y editar `.client-ai/work/*.md` con las reglas actuales | Confirmado, sin pedir aprobación y creando la carpeta |
| 6 | Política, estrategia, memoria, guía y tarea caben en los 9500 bytes de `SessionStart` y dejan sitio al resumen | **Falso en el peor caso.** Con la política por defecto sobra sitio (1299 bytes de política y 1150 de estrategia). Con la política y las reglas en su máximo quedan 275 bytes, y ni la guía cabe |
| 7 | La terminal queda utilizable para preguntar cuando Claude Code termina | Confirmado con `/exit`, con dos `Ctrl+C` (ambos dan código 0) y con `SIGTERM` (código 143) |
| 8 | La regla que deniega `client-ai workflow` cubre la ruta absoluta del ejecutable | Confirmado, también con `cd … &&`. Como en la semana 7, no se cuenta con ella para `sh -c`: detrás está la exigencia de terminal |

Cómo cambia el diseño:

- **Reparto del espacio** (supuesto 6). El máximo de la política en `SessionStart` baja de 6000 a 4500 bytes; lo recortado se sigue viendo con `config show` y se aplica igual. La guía ocupa hasta 900 bytes y los datos de la tarea hasta 300: número, título recortado y ruta del documento. Quedan unos 1000 para el resumen en el peor caso.
- **El texto original de la tarea** no cabe ahí: al retomar va en el primer mensaje, como con `--task`.
- **La pregunta al cerrar** (supuesto 7) solo se hace si Claude Code terminó con código 0. Si no, la tarea queda abierta y se indica en una línea. Cualquier respuesta que no sea `v` o `d` también la deja abierta.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `go vet` para Linux y Windows.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Marcar el plan como aprobado; actualizar `CLAUDE.md`, `context.md`, `politicas.md` y la propuesta de `practicas-gentle-ai.md` | Solo cambian archivos Markdown | Sí |
| 1 | Comprobar los supuestos 5 a 8 | Cada uno queda confirmado o falso, y se corrige este plan antes de seguir | Sí |
| 2 | Guía, nombre del documento y análisis de `test_command` | Tabla: tildes, títulos vacíos o repetidos, comillas, operadores de shell, rutas de Windows | Sí |
| 3 | `project.artifacts` y `preferences.workflow` | Se conservan comentarios, orden y finales de línea; un YAML que no se puede editar con seguridad no cambia y se indica la línea | Sí |
| 4 | `.gitignore` y huella | Sin archivo, sin salto final, con CRLF, con la línea ya puesta, enlace simbólico, worktree y documentos ya versionados; `.git` intacto | Sí |
| 5 | Migración `0005` y almacenamiento | Migrar conserva los datos; dos proyectos y dos ámbitos nunca se ven entre sí; una tarea no se cierra sin verificación válida | Sí |
| 6 | `start --task` con la pregunta | Con el Claude falso: sí, no, Enter y cancelar; la segunda vez no pregunta; sin `--task` no toca nada | Sí |
| 7 | `start --resume` y hooks | Dos tareas alternadas reciben cada una su resumen; rama distinta avisa; tarea cerrada o ajena se rechaza | Sí |
| 8 | `workflow list`, `verify`, `drop` y la pregunta al cerrar | Pasan, fallan, comando inexistente, código cambiado después o durante las pruebas; sin terminal no hacen nada; el código de salida de `start` no cambia | Sí |
| 9 | Recorrido completo con el modelo simulado | Una tarea se interrumpe, se retoma y se cierra con evidencia, en los dos modos; instancias intactas y el repositorio solo con los cambios previstos | Sí |
| 10 | Cierre | CI en verde en los tres tras el push de Mario; con su permiso, una sesión real en cada instancia | Sí, salvo la instancia de trabajo |

## Recorrido completo (tarea 9)

El 22 de diciembre de 2026, con el binario compilado, Claude Code 2.1.356 en un pseudoterminal, HOME temporal y el modelo simulado. Dos repositorios a la vez: uno de una organización, sin versionar los documentos, y uno personal, versionándolos.

- La primera sesión hizo la pregunta, creó el documento y se interrumpió con `SIGTERM` (código 143). La tarea quedó abierta y no se preguntó nada al cerrar.
- `start --resume` entregó a Claude el texto original, la ruta del documento y el resumen de su tarea. Ninguna solicitud contenía datos del otro ámbito, y retomar la tarea del otro ámbito se rechazó.
- Al salir con `/exit`, `v` ejecutó `test_command` y la tarea se cerró con esa evidencia.
- En los repositorios solo quedaron el archivo que escribió Claude, su documento y, en el modo sin versionar, la línea del `.gitignore`. No quedaron archivos de sesión.
- `workflow verify` y `drop` con `/dev/null` como entrada se rechazan.

Detalles que el plan no fijaba y se resolvieron al programar:

- `test_command` rechaza también los comodines sin comillas (`*`, `?`, `[`) y una `~` inicial: sin shell no se expanden y las pruebas podrían no ejecutar nada.
- Con `permissions.execute: deny` y `test_command` definido, la tarea no se puede verificar ni cerrar, solo descartar. Mario lo confirmó el mismo día: la política del repositorio se cumple primero.
- Cuenta la última verificación: si las pruebas pasan y luego fallan con el mismo código, la tarea queda sin verificar.
- Una tarea nueva recibe el resumen de la última sesión del proyecto hasta que tiene uno propio.

## Cierre (23 de diciembre de 2026)

Mario cerró la semana con una comprobación pendiente: la instancia de trabajo.

- **CI:** el commit `e3016c5` pasó en verde en macOS, Linux y Windows. El anterior, `87e7a9a`, no llegó a probarse en macOS porque GitHub no asignó un runner arm64; por eso las pruebas usan ahora `macos-15-intel`.
- **Sesiones reales en la instancia personal:** tres terminadas con código 0, con su inicio y su cierre en la auditoría. Una tarea se creó, se retomó y se cerró con evidencia escrita por Mario; otra se descartó.
- **Sin efectos en las instancias:** el `settings.json` de ninguna de las dos cambió.
- **Sin comprobar en una sesión real:** todo el flujo en la instancia de trabajo, probado solo con el modelo simulado, y `workflow verify` con un `test_command`, porque este proyecto no lo define.
- **Permisos:** con `execute: ask`, el valor inicial, cada comando pregunta y resulta incómodo. Mario puso `execute: allow` en su perfil personal, con las cachés de Go y sus dos hosts abiertos.

## Decisiones

Tomada por Mario el 22 de diciembre de 2026:

1. **El usuario decide si `.client-ai` se versiona.** Si dice que no, se incluye en el `.gitignore` del repositorio.

Aprobadas con este plan, el mismo día:

2. **Enfoque A:** un documento por tarea en el repositorio y el estado en SQLite. Se descartaron B, solo SQLite, porque deja poco detalle para retomar, y C, los seis documentos y cinco comandos de la especificación, por su ceremonia.
3. **Se pregunta una vez por proyecto,** al usar `--task` o `--resume` por primera vez, y no en `project add`: quien no usa tareas no recibe la pregunta.
4. **`artifacts: local` significa «en el repositorio, sin versionar».**
5. **Solo `--task` crea tareas.**
6. **El texto de la tarea se guarda** en SQLite.
7. **Una tarea se cierra solo con evidencia vigente,** y la obtiene la persona con `workflow verify`, no el agente.
8. **Claude elige el flujo;** `client-ai` no clasifica el tipo de tarea ni registra cada paso.

## Límites conocidos

- El `.gitignore` se comparte: si se confirma, la respuesta «no» de una persona vale para todo el equipo.
- `test_command` se ejecuta fuera del sandbox, con los permisos de la persona, sobre código que pudo escribir Claude. Es lo mismo que ejecutar las pruebas a mano.
- Unas pruebas en verde no demuestran que la tarea esté bien hecha. La revisión llega en la semana 9.
- La huella no ve los archivos ignorados por Git, como un `.env` o una dependencia instalada.
- El número de una tarea es local; en un documento versionado, otra persona no puede usarlo con `--resume`.
- Si dos sesiones trabajan a la vez en la misma tarea, queda el resumen de la última que termina.
