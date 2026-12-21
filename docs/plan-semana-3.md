# Plan de la semana 3: Perfiles y Policy Resolver

Aprobado por Mario el 21 de diciembre de 2026.

## Contexto

Las semanas 1 y 2 dejaron la lectura y la validación de todos los archivos, el registro de proyectos y la tabla de claves de `internal/policy/schema.go`, que ya indica la regla de fusión, las capas y el valor inicial de cada una. Falta combinarlas: hoy ningún comando dice qué política se aplica a un repositorio.

El entregable es una «política efectiva explicable, `personal` y `company` aislados» (`especificacion.md` §«Orden de construcción»). La semana se cierra cuando los casos de `politicas.md` §«Conflictos resueltos» pasan como pruebas automáticas en los tres sistemas.

**Qué entra:** identificar el repositorio, fusionar las cinco capas, aplicar las excepciones y las reglas fijas que se pueden calcular, los avisos `AVI-301` a `AVI-304`, el hash y el comando `client-ai config show`.

**Qué no entra:**

- `start` y sus opciones de tarea, la traducción a permisos y hooks de Claude Code y `AVI-305` (semana 4).
- Guardar los avisos y el hash en la auditoría. El resolver los devuelve; se guardarán cuando existan sesiones (semana 4). Esta semana no hay migraciones de SQLite.
- Los modelos por rol iniciales, y el significado de `topology` y `workflow` (semanas 5 y 6). Se resuelve qué capa gana y el texto pasa sin interpretarse.

No hacen falta dependencias nuevas.

## Lo que verá el usuario

```
client-ai config show [proyecto] [--key <clave>]
```

Sin `proyecto`, identifica el repositorio de la carpeta actual. Solo lee. Muestra cada valor efectivo con su origen, las convenciones, los avisos y el hash. Con `--key` explica una sola clave:

```
$ client-ai config show project-a --key model
Modelo: sonnet

  Pedido:     opus     projects/project-a.yaml
  Descartado: haiku    profiles/company.yaml (menor precedencia)
  Límite:     haiku, sonnet    organizations/company/models.yaml
  Ajuste:     opus no está autorizado; se usa el permitido más cercano
```

Un error (`CFG`, `POL` o `ID`) impide mostrar la política y termina con un código distinto de cero.

## Diseño

| Pieza | Dónde | Qué hace |
| --- | --- | --- |
| Valores por capa | `internal/policy/layer.go` | Convierte un archivo ya validado en valores con su archivo y línea. Distingue ausente de lista vacía |
| Resolver | `internal/policy/resolve.go` | `Resolve(Input) (*Effective, core.Diagnostics)`. No lee disco ni reloj: recibe las capas, las excepciones y la fecha |
| Identificación | `internal/project/identify.go` | Contrasta ruta, remote y registro; devuelve el proyecto o un `ID-2xx` |
| Unión | `internal/cli/effective.go` | Carga los archivos que aplican y llama al resolver. `start` usará la misma función |
| Comando | `internal/cli/config.go` | `config show` |

La fusión recorre la tabla del esquema: una función por regla (`MergeMin`, `MergeIntersection`…), no una por clave. La alternativa, código propio para cada clave, repetiría lo que la tabla ya dice.

`Exception` pasa de `internal/organization` a `internal/policy`, porque `organization` ya importa `policy` y al revés habría un ciclo.

### Fusión

- **Orden de los avisos.** El resultado de `policy` no depende del orden, pero `AVI-301` sí. Se evalúa organización, perfil, repositorio y tarea: una capa recibe el aviso si pide más de lo que dejaron las anteriores. Así, un proyecto que restringe a su perfil no genera un aviso, y uno que pide más, sí.
- **Valor inicial.** En un proyecto de una organización es un techo. En uno personal solo se usa si ni el perfil ni el proyecto definen la clave; la tarea nunca puede superarlo.
- **Reglas fijas.** `production: deny` y el paso `verify` se aplican al final. Las demás se incluyen en el resultado como texto y las impone el adaptador de la semana 4.
- **Excepciones.** Reemplazan el valor de la capa 3 hasta el final del día de `expires`, en hora local. Las vencidas dan `AVI-303`.
- **Preferencias.** `AVI-302` aparece solo si una persona pidió el valor ajustado. Si se recorta un valor inicial del producto, se ve en la explicación, sin aviso.
- **Hash.** SHA-256 del JSON canónico con el proyecto, el ámbito, los valores efectivos y las convenciones. No incluye rutas ni orígenes: la misma política da el mismo hash en cualquier computadora.

### Identificación

Además de la tabla de `politicas.md`, se cubren estos casos que hoy pasarían inadvertidos:

- **Ruta repetida.** Si dos proyectos usan la misma carpeta, el registro conserva el primero por orden alfabético. Resolver con ese podría elegir el ámbito equivocado, así que `CFG-005` detiene a los dos.
- **Organización con errores.** Si no se puede leer una organización, faltan sus patrones de remote y un repositorio suyo podría pasar por personal. Cualquier error en `organizations/` detiene la identificación.
- **Archivo de proyecto con errores.** Si el repositorio no aparece y hay archivos de proyecto que no se pudieron leer, el mensaje envía a `config validate` en vez de proponer solo `project add`.
- **Edición manual.** `ID-203` se comprueba con el remote real y con `repository_url`, no solo al registrar.
- **Remote añadido o quitado después del registro.** Es una discrepancia: `ID-201`.
- **Worktrees.** Si la carpeta no está registrada, se busca su repositorio principal con `git worktree list --porcelain`.

Fuera de estos casos, un error en otro proyecto no afecta al actual. Se compara solo el remote `origin`, como en la semana 1: un fork personal con la empresa en `upstream` no se detecta.

## Tareas en orden

Cada tarea empieza por sus pruebas y termina con `gofmt -l .`, `go vet ./...` y `go test ./...` en verde, y con `GOOS=linux` y `GOOS=windows go vet ./...`.

| # | Tarea | Cómo se comprueba | Hecho |
| --- | --- | --- | --- |
| 0 | Marcar este plan como aprobado; anotar las decisiones en `context.md`; actualizar «Fase actual» en `CLAUDE.md` | Solo cambian archivos Markdown | S |
| 1 | Valores por capa y carga del perfil del ámbito | Tabla: clave ausente, lista vacía, cada tipo; perfil inexistente da una capa vacía | S |
| 2 | Fusión de `policy`, valores iniciales, reglas fijas, `AVI-301` y `POL-102` | Tabla por regla de fusión, con y sin organización; ninguna combinación de capas cambia `production` ni quita `verify` | S |
| 3 | Patrones de `network.allowed_hosts` (decisión 4) | Tabla: exacto con comodín, comodín dentro de otro, sin nada en común; un patrón no admitido da `CFG-003` | S |
| 4 | Excepciones: aplicación, `AVI-303` y `POL-103` por proyecto ajeno | Último día vigente a las 23:59, día siguiente a las 00:00; el repositorio aún puede restringir | S |
| 5 | Preferencias y `AVI-302` | Tabla del modelo más cercano; recorte de agentes; `models_by_role` rol por rol | S |
| 6 | Convenciones y `AVI-304` | Bloqueada, sin bloquear, acumulación | S |
| 7 | Hash y explicación | Mismo hash con otro orden de listas o de claves; cambia si cambia un valor; la explicación coincide con el ejemplo del documento | S |
| 8 | Identificación: `ID-201`, `ID-202`, `ID-203` y worktrees | Repositorios Git temporales: una prueba por fila de la tabla y por caso de la sección anterior | S |
| 9 | `config show` | Con HOME temporal: por carpeta, por id y con `--key`; un error en otro proyecto no lo detiene; no escribe ningún archivo | S |
| 10 | Casos de `politicas.md` §«Conflictos resueltos», de extremo a extremo | Los YAML del documento, copiados tal cual, con fecha fija del 21 de diciembre de 2026; `project-b` también el 1 de abril de 2027 | S |
| 11 | Cierre | CI en verde en los tres tras el push de Mario; con su permiso, `config show` real en esta Mac, sin cambios en `~/.client-ai`, `~/.claude` ni `~/.claude-sdc` | Falta la CI |

El aislamiento se prueba en las tareas 8 y 10: un proyecto personal nunca carga `profiles/<organización>.yaml` ni `organizations/`, y uno de la organización nunca carga `profiles/personal.yaml`. La única lectura cruzada es la de los patrones de remote, necesaria para `ID-203`.

## Cómo quedó (21 de diciembre de 2026)

Las tareas 0 a 10 están terminadas. La 11 espera el push de Mario para comprobar la CI en los tres sistemas. En macOS pasa toda la suite; Linux y Windows solo se comprobaron con `go vet` cruzado.

- **`config show` real en esta Mac:** no hay proyectos registrados, así que solo se comprobó `ID-202`. `~/.client-ai` y los archivos de configuración de las dos instancias no cambiaron.
- **Casos del documento:** la prueba extrae los YAML de `docs/politicas.md` en vez de copiarlos. Si el documento cambia, la prueba lo usa tal como quede.
- **Fusión:** las funciones por regla están en `internal/policy/merge.go`, y la explicación en `explain.go`.
- **Reglas fijas:** `production` y `verify` parten del valor del producto, en vez de aplicarse al final. El resultado es el mismo, y toda capa que pida ampliarlas recibe `AVI-301`, incluida la organización.

Ajustes que no estaban en el plan, todos hacia lo más estricto:

- **Remote de otra organización.** Un proyecto de una organización cuyo remote pertenece a otra también se detiene con `ID-203`. `project add` ya lo rechazaba; faltaba el caso de la edición manual.
- **Mayúsculas en los remotes.** `MatchRemote` distinguía mayúsculas en la ruta: con el patrón `github.com/acme/*`, `github.com/ACME/x` pasaba por personal. Ahora no las distingue.
- **Enlaces rotos.** Un perfil o archivo de organización que es un enlace simbólico roto da `CFG-001`; antes contaba como ausente.
- **Excepción sobre un proyecto ajeno.** `POL-103` es un error en `organizations/`, así que detiene la identificación de todos los proyectos hasta corregirlo.

## Decisiones

Mario aprobó las siete propuestas tal como están el 21 de diciembre de 2026.

1. **Excepciones con vencimiento.** Siguen «por confirmar» en `context.md`, aunque la semana 1 ya valida su estructura. Propongo confirmarlas; sin ellas, ampliar un límite para un repositorio obliga a ampliarlo para todos.
2. **Tarea que pide un modelo no autorizado.** Propongo ajustarlo con un aviso, como en las demás capas, en vez de detener la sesión.
3. **Excepción para un proyecto que no está registrado en esta computadora.** `POL-103` habla de un «proyecto ajeno». Propongo que sea un error solo si el proyecto está registrado en otro ámbito. Si no está registrado, se ignora: la política se copia a varias computadoras y no todas tienen los mismos repositorios. El costo es que un `project` mal escrito no se detecta.
4. **Patrones de hosts.** El documento los permite sin definir su sintaxis. Propongo admitir solo el nombre exacto y `*.dominio`, que cubre los subdominios pero no el dominio mismo. Así la intersección se calcula sin ambigüedad.
5. **`preferences.tools`.** El documento dice que «se quitan las no autorizadas», pero ninguna clave de `policy` autoriza herramientas. Propongo quitar las de servidores MCP no permitidos (`mcp__<servidor>__…`) y dejar pasar las demás como simple preferencia, que no concede permisos.
6. **Tareas con varios repositorios (`ID-204`).** Ningún comando acepta todavía más de un proyecto. Propongo dejarlo para cuando exista el primero.
7. **Confirmación de `ID-201`.** Confirmar autoriza una sesión, así que propongo que la pregunta llegue con `start` en la semana 4. Hasta entonces, `config show` informa la discrepancia y termina con error.
