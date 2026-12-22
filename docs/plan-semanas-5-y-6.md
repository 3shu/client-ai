# Plan de las semanas 5 y 6: Orquestador

Propuesto y aprobado por Mario el 22 de diciembre de 2026: primero el enfoque y las cinco decisiones, y después este detalle.

## Contexto

`client-ai start` ya abre la instancia correcta con su política, pero trata igual una errata que una migración. Estas dos semanas añaden clasificación, estrategia, modelos por rol y presupuesto (`especificacion.md` §«Orquestador»).

**Qué entra:** `start --task`, el clasificador, cinco roles, los límites de agentes, los escalamientos con motivo y el registro de cada subagente.

**Qué no entra:**

- Memoria (semana 7), flujos y tareas que se retoman (semana 8). Por eso todavía no hay tabla `tasks`.
- Skills por rol y revisión obligatoria (semana 9). En riesgo alto, la revisión se pide y se registra, pero no se impone.
- Tareas con varios repositorios (`ID-204`) y servidores MCP.
- Límite en dólares y costo estimado: Claude Code solo limita el gasto en modo no interactivo.

No hacen falta dependencias nuevas. El [diseño del orquestador](https://claude.ai/artifact/EjL5SVZMr9FGdnRCRmmFcb) no se pudo consultar; si contradice este plan, decide Mario.

## Lo que verá el usuario

```
$ client-ai start --task "Migrar la tabla de sesiones"
Proyecto   my-app (personal)
Instancia  personal
Tarea      riesgo alto (migración); hasta 4 subagentes
Modelo     opus
Política   3f9a1c… (detalle: client-ai config show)
Resumen    se carga el de la sesión anterior
```

Claude Code se abre con la tarea como primer mensaje. Sin `--task`, todo sigue como hoy y cada solicitud se clasifica dentro de la sesión. Al cerrar se muestra una línea con los subagentes, los escalamientos y los tokens, o «consumo desconocido».

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Clasificador, presupuesto y escalamientos | `internal/orchestrator` | Funciones puras: del texto al perfil, y del estado a permitir o bloquear |
| Plantillas de los roles | `internal/orchestrator` | Descripción, instrucciones y herramientas de cada rol |
| Traducción a Claude Code | `internal/claude` | `--agents`, variables de límites y hooks |
| Registro | `internal/storage` | Migración `0003` |
| Comandos | `internal/cli/start.go`, `hook.go` | `--task` y los hooks nuevos |

El orquestador lee la política efectiva y no puede cambiarla. Es un solo paquete; se dividirá si crece.

### Clasificación

Las reglas reconocen palabras completas en español e inglés, sin distinguir mayúsculas ni tildes. Guardan qué señal decidió, nunca el texto de la tarea.

| Perfil | Señales | Subagentes por solicitud | Modelo principal con `--task` |
| --- | --- | --- | --- |
| Bajo | Cambio pequeño evidente (errata, comentario, renombrar) y ninguna señal de riesgo | 0 | Haiku |
| Medio | Ninguna señal clara. Es el valor por defecto | 2 | El preferido; Sonnet si no hay |
| Alto | Autenticación, permisos, pagos, migraciones, borrado de datos, criptografía; o un trabajo amplio evidente | 4 | Opus |
| Crítico | Varias señales de riesgo distintas, o producción | 6 | Opus |

- El modelo elegido entra como preferencia de la capa de tarea, igual que `--model`. Así se ajusta a la política con `AVI-302` y `config show` no necesita lógica nueva. `--model` gana.
- **Dentro de una sesión el perfil solo sube.** Si no, un «sí, sigue» dejaría a una tarea compleja sin subagentes.
- Cada solicitud de la persona reinicia los contadores. Así una respuesta suya autoriza a continuar.
- Claude puede tratar una tarea como más arriesgada. Un Reviewer y un Security Reviewer por solicitud no cuentan para el presupuesto, para que este nunca impida revisar.
- Detectar palabras no es un control de seguridad: una tarea peligrosa descrita con otras palabras queda en «medio». La protección sigue siendo la política.

### Estrategia

`SessionStart` entrega una guía corta: trabajar sin subagentes por defecto; delegar solo si la investigación no cabe en el contexto, hay unidades independientes o hace falta verificación; indicar el motivo; pasar documentos por su ruta, sin parafrasearlos. `UserPromptSubmit` añade una línea con el perfil, la señal y el presupuesto.

`preferences.topology` admite `auto` y `solo`; otro valor es `CFG-003`. `solo` desactiva los subagentes.

### Roles

| Rol | Modelo inicial | Herramientas |
| --- | --- | --- |
| Explorer | Haiku | Lectura |
| Implementer | Sonnet | Lectura, escritura y comandos. Escribe código, pruebas y documentación |
| Reviewer | Sonnet | Lectura y comandos |
| Architect | Opus | Lectura |
| Security Reviewer | Opus | Lectura y comandos |

- Los modelos iniciales pasan a ser valores del producto en `models_by_role`, así que `config show` ya los explica y la política los ajusta.
- Se pasan con `--agents` y nombres `client-ai-<rol>`: esa opción gana a los agentes del repositorio con el mismo nombre, y no se debe tapar ninguno.
- Las herramientas de un rol no conceden permisos: las reglas de la sesión se aplican igual. «Lectura y comandos» no impide escribir con un comando; lo limitan `permissions.execute` y el sandbox.
- `tester` y `documenter` siguen siendo claves válidas. Si una capa las define, se avisa con `AVI-306`, un código nuevo.

### Límites

| Límite | Cómo se aplica |
| --- | --- |
| Agentes simultáneos: `parallel_agents`, ya recortado por la política | `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` |
| `max_delegation_depth` | `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` |
| Cualquiera de los dos en 0, o `topology: solo` | `deny` de `Agent`, porque Claude Code ignora un 0 en esas variables |
| Presupuesto y `max_escalations` | Hook `PreToolUse` |
| Workflows, que escapan al límite de simultáneos | `disableWorkflows: true` siempre; hoy solo si el repositorio amplía los modelos |
| Copias de la conversación (*forks*) | `CLAUDE_CODE_FORK_SUBAGENT=0`. Además, permite a Claude esperar a un subagente |

Las variables van en `env` de los settings de la sesión y se escriben **después** de anular las del repositorio. En el orden contrario, un repositorio que definiera la misma variable borraría el límite.

### Escalamientos

Hay escalamiento cuando la llamada a un rol pide un modelo superior al suyo. El hook exige en las instrucciones una línea `Motivo de escalamiento: …`; sin ella, bloquea y explica cómo corregirlo. Al superar `max_escalations` o el presupuesto, bloquea e indica a Claude que pida una decisión.

Los agentes del repositorio y los integrados no tienen modelo de referencia: cuentan para el presupuesto, no como escalamiento, y siguen sujetos a `models.allowed`.

### Hooks nuevos o ampliados

| Hook | Función | Si falla |
| --- | --- | --- |
| `UserPromptSubmit` | Clasifica, reinicia contadores y añade la estrategia | La sesión sigue con el perfil y los contadores anteriores |
| `PreToolUse` (`Agent`, `Task`, `SendMessage`) | Además del modelo, comprueba presupuesto y escalamientos, y registra el lanzamiento | Bloquea |
| `PreToolUse` (`CronCreate`, `ScheduleWakeup`) | El presupuesto pasa a ser por sesión | Bloquea |
| `PostToolUse` (`Agent`, `Task`) | Guarda el identificador y el modelo real | La sesión sigue |
| `PostToolUseFailure` (`Agent`, `Task`) | Marca el lanzamiento como fallido | La sesión sigue |
| `SubagentStop` | Guarda el final y el consumo | La sesión sigue |

`UserPromptSubmit` también se dispara cuando un subagente termina y cuando vence una tarea programada. Esos avisos no pueden reiniciar los contadores, o el presupuesto no limitaría nada. Los primeros se distinguen; los segundos no, y por eso el presupuesto pasa a ser por sesión en cuanto Claude programa algo.

### Registro y consumo

La migración `0003` crea `agent_runs`, con cada lanzamiento (sesión, proyecto, ámbito, solicitud, rol, modelo pedido, escalamiento, motivo e inicio), y `agent_ends`, con el final, el modelo real y los tokens de cada subagente. Son dos tablas porque el final puede llegar antes que el identificador del lanzamiento. El perfil y la solicitud actual se guardan en `sessions`. El ámbito se toma de la sesión, como en la auditoría.

- Varios subagentes pueden lanzarse a la vez: contar y registrar ocurre en una sola transacción.
- Se guarda el motivo sin secretos reconocibles y con tamaño limitado. Nunca las instrucciones ni la respuesta.
- El consumo solo podría leerse de la transcripción del subagente. Se abre en modo lectura, solo si está dentro de la instancia de la sesión, y se extraen el modelo y los tokens. Su formato no está documentado: si no se reconoce, el consumo queda **desconocido**, nunca en cero.

### Escritura en paralelo

No se permite: el supuesto 6 resultó falso. En paralelo solo se lee, y el hook rechaza un segundo Implementer mientras el primero siga activo.

## Supuestos comprobados (tarea 1)

Comprobados el 22 de diciembre de 2026 con Claude Code 2.1.355 en macOS y el método de la semana 4: Claude Code real, HOME temporal y modelo simulado. No usa cuentas ni gasta tokens.

| # | Supuesto | Resultado |
| --- | --- | --- |
| 1 | `--agents` se combina con `--setting-sources project,local`, y la tarea funciona como primer mensaje aunque empiece por `-` | Confirmado, con `--` antes de la tarea |
| 2 | Las variables de límites funcionan desde `--settings` y ganan a las del repositorio | Confirmado en las tres: con 1 frente a 9 se rechaza el segundo subagente; con profundidad 1 frente a 3, el subagente no recibe `Agent`; con *forks* en 0 frente a 1, no se ofrecen. `deny` de `Agent` quita la herramienta |
| 3 | Un aviso de subagente se distingue de un mensaje de la persona en `UserPromptSubmit` | Confirmado: empieza por `<task-notification>`. **Falso para las tareas programadas**: llegan igual que un mensaje escrito |
| 4 | Reanudar un subagente con `SendMessage` pasa por un hook | Confirmado: `PreToolUse` recibe `SendMessage` con el identificador |
| 5 | La transcripción trae los tokens de cada respuesta y está completa en `SubagentStop` | Confirmado, también al reanudar: es acumulativa |
| 6 | Un subagente en un worktree puede escribir, usar Git y probar dentro del sandbox, sin tocar la copia principal | **Falso.** Escribe y confirma en su worktree, pero un comando suyo también escribió en la copia principal: el sandbox abre todo el repositorio. Además, el worktree parte del remoto y no del `HEAD` local |
| 7 | `PostToolUse` y `SubagentStop` permiten unir cada final con su lanzamiento, en cualquier orden | Confirmado por el identificador del subagente. En primer plano el final llega antes que `PostToolUse` |

Cómo cambia el diseño:

- **Paralelo solo para leer** (supuesto 6). El hook rechaza un segundo Implementer mientras otro siga activo.
- **Tareas programadas** (supuesto 3). Desde que Claude usa `CronCreate` o `ScheduleWakeup`, ningún mensaje reinicia los contadores y el presupuesto pasa a ser por sesión. Los mensajes de otras sesiones tampoco se distinguen: se rechazan con `crossSessionInbound: refuse`.
- **Reanudar cuenta como lanzar** (supuesto 4) y sigue el mismo presupuesto. `SendMessage` solo se permite hacia subagentes de la propia sesión, para que nada salga hacia otra sesión, que puede ser de otro ámbito.
- **Finales que no llegan** (supuesto 7). Detener un subagente no dispara `SubagentStop`, pero su aviso trae el identificador. Tras `Esc` no llega nada: el siguiente mensaje de la persona cierra los lanzamientos sin respuesta. Un lanzamiento que Claude Code rechaza no gasta presupuesto.
- **La respuesta a `AskUserQuestion` no pasa por `UserPromptSubmit`**, así que no reinicia los contadores. Al bloquear, se pide a Claude que termine su turno y pregunte en texto.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `go vet` para Linux y Windows.

| # | Semana | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- | --- |
| 0 | 5 | Marcar el plan como aprobado; actualizar «Fase actual» en `CLAUDE.md` y las propuestas resueltas | Solo cambian archivos Markdown | Sí |
| 1 | 5 | Comprobar los siete supuestos | Cada uno queda confirmado o falso, con su salida, y se corrige este plan antes de seguir | Sí |
| 2 | 5 | Clasificador | Tabla de textos en ambos idiomas: tildes, palabras parecidas (`author` no es `auth`), texto vacío y varias señales | Sí |
| 3 | 5 | Esquema: modelos por rol, `topology` y `AVI-306` | Tabla: cada rol se ajusta a los modelos permitidos; `politicas.md` queda al día | Sí |
| 4 | 5 | Roles y límites en la traducción | Tabla con 0, 1 y N; un repositorio que define las mismas variables no cambia el límite | Sí |
| 5 | 5 | `start --task` | Con el Claude falso: llega la tarea exacta; `--model` gana; Opus no permitido se ajusta; sin `--task` nada cambia | Sí |
| 6 | 5 | Hook `UserPromptSubmit` | El perfil no baja; un aviso de subagente no reinicia los contadores; un fallo no detiene la sesión | Sí |
| 7 | 6 | Migración `0003` y registro | Migrar conserva los datos; ninguna fila queda sin ámbito; lanzamientos simultáneos no superan el presupuesto | Sí |
| 8 | 6 | Presupuesto y escalamientos | Tabla: sin motivo, con motivo, en el límite y por encima; revisores fuera del presupuesto; sin base de datos, bloquea | Sí |
| 9 | 6 | Consumo y línea de cierre | Transcripciones de ejemplo: completa, cortada, desconocida y fuera de la instancia | Sí |
| 10 | 6 | Recorrido completo | Una tarea pequeña no crea subagentes; una compleja crea varios con modelos distintos; el límite detiene; repositorio e instancias intactos | Sí |
| 11 | 6 | Cierre | CI en verde en los tres tras el push de Mario; con su permiso, una sesión real en cada instancia | Sí |

### Recorrido real (tarea 10)

El 22 de diciembre de 2026, con el binario compilado, Claude Code 2.1.355 y el modelo simulado:

- Una tarea de riesgo alto lanzó cuatro subagentes con Haiku, Sonnet y Opus. Se rechazaron un segundo Implementer, un escalamiento sin motivo, el quinto subagente y la reanudación de uno terminado.
- La línea de cierre mostró los tokens leídos de las transcripciones. Una tarea pequeña no creó ninguno.
- El repositorio intentaba ampliar los límites con `env`; prevaleció la política (`AVI-305`). Quedó sin cambios y sin archivos de sesión.

La tarea 7 se hizo antes que la 6, porque el hook `UserPromptSubmit` necesita sus tablas.

## Cierre (22 de diciembre de 2026)

La CI del commit `b30ee49` pasó en verde en macOS, Linux y Windows.

- **Sesiones reales:** tres con `start --task` y Claude Code 2.1.355, dos en la instancia personal y una en la de trabajo. Cada ámbito abrió la suya, y las tres terminaron con código 0 y con su inicio y su cierre en la auditoría.
- **Clasificación y modelos:** las dos tareas de riesgo alto usaron Opus y lanzaron un Explorer con Haiku y un Reviewer con Sonnet cada una; los tokens de los cuatro quedaron registrados. La tarea pequeña usó Haiku y no creó subagentes.
- **Sin efectos fuera de `~/.client-ai`:** el `settings.json` de las dos instancias y los dos repositorios no cambiaron, y no quedaron archivos temporales de sesión.
- **Sin comprobar en una sesión real:** los escalamientos, los bloqueos por falta de motivo o por presupuesto, y que el perfil no baje entre solicitudes. Cada sesión real tuvo una sola solicitud. Solo se han comprobado con las pruebas automáticas y, los bloqueos, también con el modelo simulado de la tarea 10.

## Decisiones

Aprobadas por Mario el 22 de diciembre de 2026:

1. **Clasificación** con reglas simples y criterio de Claude, en lugar de las seis puntuaciones de la especificación. Se descartó puntuar con reglas fijas, por su precisión falsa, y preguntar a Haiku, por su costo y espera.
2. **Cinco roles.** El Implementer escribe también pruebas y documentación. `tester` y `documenter` quedan sin efecto y con aviso.
3. **Presupuesto** por número de subagentes: 0, 2, 4 o 6. Los tokens se registran si se pueden leer; no se estima el costo previo.
4. **Escalamiento** con motivo escrito y bloqueo al superar el límite.
5. **Escritura en paralelo** solo si los worktrees funcionan con el sandbox.

Aprobadas con este detalle, el mismo día:

- El perfil solo sube durante la sesión, y cada solicitud de la persona reinicia los contadores.
- Un Reviewer y un Security Reviewer por solicitud no cuentan para el presupuesto.
- `topology` admite solo `auto` y `solo`.
- Los workflows y los *forks* de Claude Code quedan desactivados en todas las sesiones.
- `client-ai` lee, sin modificarla, la transcripción de los subagentes para obtener los tokens.

## Límites conocidos

- Que Claude trate una tarea como más arriesgada no amplía su presupuesto: solo lo amplía un mensaje de la persona. Si no, podría saltarse el límite.
- La tarea se pasa como argumento de `claude`, así que otros procesos de la computadora pueden verla mientras dura la sesión. No debe contener secretos; `start` rechaza los de formato conocido.
- Un segundo escritor solo se detecta por el rol: los agentes del repositorio y los integrados que escriben, como `general-purpose`, no cuentan como Implementer. Una skill del repositorio con `context: fork` crea un subagente sin pasar por la herramienta `Agent`, así que no gasta presupuesto.
- Claude decide cuándo delegar y cómo dividir el trabajo. `client-ai` impone límites y modelos, no la calidad de esa decisión.
