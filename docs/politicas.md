# Policy Resolver y configuración por capas

Copia del 21 de diciembre de 2026.

Las políticas se combinan y gana la más restrictiva. Las preferencias se eligen y gana la capa más específica, siempre dentro de lo que las políticas permiten.

## Regla de precedencia

Hay cinco capas: 1 producto, 2 perfil, 3 organización, 4 repositorio y 5 tarea. El bloque del YAML donde se escribe una clave decide cómo se resuelve.

| Bloque | Qué expresa | Quién gana |
| --- | --- | --- |
| `policy` | Límites, permisos y obligaciones | La regla más restrictiva entre las capas |
| `preferences` | Lo que se desea usar | La capa más específica: 5, 4, 2, 1 |
| `conventions` | Reglas de código, por identificador | 4, 3, 2, salvo que la organización bloquee la regla |

El resolver sigue siempre este orden:

1. Identifica el repositorio, su organización y su perfil.
2. Valida todos los archivos que aplican. Un error detiene el inicio de la sesión.
3. Prepara la capa 3. Aplica las excepciones vigentes y completa con el valor inicial del producto toda política que la organización no defina.
4. Combina `policy` de las capas 2, 3 y 4 con la regla de cada clave. Si ninguna la define, usa el valor inicial de la capa 1.
5. Aplica la capa 5, que solo puede restringir más.
6. Aplica las reglas fijas del producto.
7. Elige cada preferencia de la capa más específica que la defina y la ajusta a la política resultante.
8. Emite la configuración efectiva, con el origen de cada valor y un hash para la auditoría.

Tres precisiones evitan ambigüedades:

- **Un valor inicial no es un techo.** En un repositorio personal, el perfil o el proyecto pueden superarlo. En uno corporativo sí actúa como techo cuando la organización no dice nada, por el paso 3.
- **Ausente, vacío y nulo son distintos.** Una clave ausente no opina. Una lista de permitidos vacía no permite nada. Un valor nulo es un error, salvo en `project.organization`.
- **Pedir de más no es un error.** Si una capa intenta ampliar un límite, el valor se descarta, se muestra un aviso y queda auditado.

*Diagram: La política limita a la preferencia, nunca al revés (de las capas a la configuración efectiva)*

1 Producto · valor inicial\
2 Perfil · uno por sesión\
3 Organización · si la tiene\
4 Repositorio

## Capas y perfiles

Cada sesión usa un solo perfil y, como máximo, una organización. Así las reglas personales nunca llegan a un repositorio corporativo.

| Capa | Dónde vive | Qué puede definir |
| --- | --- | --- |
| 1. Producto | Dentro del binario | Valores iniciales de todas las claves |
| 2. Perfil | `profiles/<perfil>.yaml` | `preferences`, `policy`, `conventions` |
| 3. Organización | `organizations/<id>/*.yaml` | `policy`, `conventions`, `exceptions`; no define `preferences` |
| 4. Repositorio | `projects/<id>.yaml` | `project`, `policy`, `conventions` y algunas `preferences` |
| 5. Tarea | Opciones de `client-ai start` o archivo de tarea | `preferences` y `policy`, solo para restringir |

La capa 5 la escribe una persona. El texto del prompt, un README o una respuesta del agente no son una fuente de configuración.

### Perfil `personal`

Se aplica cuando el proyecto tiene `organization: null`. La capa 3 no existe, y tus límites salen del perfil y del archivo del proyecto. Las reglas fijas siguen vigentes.

### Perfil `company`

Se aplica cuando el proyecto pertenece a la organización `company`. El archivo `profiles/company.yaml` guarda tus preferencias al trabajar para ella. La política corporativa está aparte, en `organizations/company/`.

El perfil se deduce de la organización y no se declara: el proyecto de `acme` usa `profiles/acme.yaml`. Por eso desaparecen `policy.profile`, `policy.security` y `policy.workflow` del ejemplo original (L1981). Si el archivo del perfil no existe, la capa 2 queda vacía.

## Identificación del repositorio

El ámbito sale de contrastar tres datos: la ruta, el remote de Git y el registro local. Ante una discrepancia, Client AI pregunta y nunca supone que un repositorio es personal.

| Situación | Resultado |
| --- | --- |
| Registrado; ruta y remote coinciden | Continúa |
| Registrado sin `repository_url` y sin remote | Continúa y lo identifica por la ruta |
| Registrado; el remote no coincide | Pide confirmación; sin terminal interactiva, falla con `ID-201` |
| Sin registrar | No inicia; propone `client-ai project add` (`ID-202`) |
| Registrado como personal; el remote es de una organización | No inicia (`ID-203`) |
| Tarea con repositorios de ámbitos distintos | No inicia (`ID-204`) |

- Los remotes se comparan normalizados: `git@github.com:company/x.git` y `https://github.com/company/x` equivalen a `github.com/company/x`.
- Un worktree hereda la identidad y los límites de su repositorio principal.
- Una tarea puede abarcar varios repositorios de la misma organización. Los permisos se evalúan por repositorio. Los modelos y límites de la sesión toman el valor más restrictivo de todos.

## Reglas de fusión por clave

Cada clave tiene una sola regla de fusión, y esta tabla es también el esquema de referencia. Una clave que no figure aquí es un error.

### `policy`: gana lo más restrictivo

Se puede definir en las capas 2, 3, 4 y 5.

| Clave | Tipo | Fusión | Valor inicial |
| --- | --- | --- | --- |
| `models.allowed` | Lista de `haiku`, `sonnet`, `opus` | Intersección | Los tres |
| `limits.max_parallel_agents` | Entero ≥ 0 | Mínimo | 3 |
| `limits.max_delegation_depth` | Entero ≥ 0 | Mínimo | 1 |
| `limits.max_escalations` | Entero ≥ 0 | Mínimo | 2 |
| `permissions.read` | `allow`, `ask`, `deny` | `deny` > `ask` > `allow` | `allow` |
| `permissions.write` | Igual | Igual | `allow` |
| `permissions.execute` | Igual | Igual | `ask` |
| `permissions.infrastructure` | Igual | Igual | `ask` |
| `permissions.production` | Igual | Igual | `deny`, fijo |
| `commands.deny` | Lista de patrones | Unión | Vacía |
| `workspace.additional_directories` | Lista de carpetas | Intersección | Vacía |
| `network.allowed_hosts` | Lista de hosts | Intersección | Vacía |
| `mcp.allowed_servers` | Lista de identificadores | Intersección | Vacía |
| `quality.tests_required` | Booleano | Gana `true` | `false` |
| `quality.review_minimum` | `low`, `medium`, `high` | Máximo | `low` |
| `workflow.required_steps` | Lista de pasos | Unión | `[verify]`, fijo |
| `memory.share_between_projects` | Booleano | Gana `false` | `false` |

- **Valores propios de cada repositorio.** En el ámbito personal, si el repositorio define `permissions.execute`, `workspace.additional_directories` o `network.allowed_hosts`, su valor sustituye al del perfil, también para ampliarlo: los repositorios no comparten autonomía ni cachés. El shell escribe las tres al registrar un repositorio, aunque estén vacías. Con una organización no cambia nada: gana lo más restrictivo.
- `read` y `write` se refieren solo al workspace autorizado.
- `workspace.additional_directories` abre carpetas a los comandos, para las cachés de herramientas (`~/go/pkg/mod`). Forman parte del workspace autorizado solo para ellos: las herramientas de archivos del agente siguen dentro del repositorio. Con `write: deny` quedan en solo lectura.
  - Cada una es una ruta absoluta o empieza por `~/`, sin comodines ni `..`. La intersección compara el texto, así que las capas deben escribirla igual.
  - `start` se detiene (`CFG-003`) si una coincide con un proyecto registrado, `~/.client-ai`, una instancia, la carpeta personal entera o un lugar con credenciales. Si no existe, no se abre y se avisa.
  - Conviene indicar la caché exacta. Una carpeta con programas, como `~/go/bin`, dejaría que un comando modificara lo que después se ejecuta fuera del sandbox.
- Si se usan patrones en `network.allowed_hosts`, un host pasa solo cuando lo admiten todas las capas que definen la lista. La lista no incluye el tráfico propio de Claude Code hacia el modelo.
- `quality.review_minimum` fija la revisión mínima para cerrar una tarea: `low`, solo las pruebas; `medium`, además un Reviewer; `high`, un Reviewer, un Security Reviewer y la aprobación de una persona. El riesgo de la tarea puede exigir más, nunca menos.
- Los pasos válidos son `explore`, `diagnose`, `proposal`, `specification`, `design`, `tasks`, `plan`, `implement`, `apply` y `verify`. Se ejecutan en el orden del workflow, no en el de la lista.

### `preferences`: gana lo más específico

| Clave | Capas | Ajuste a la política | Valor inicial |
| --- | --- | --- | --- |
| `model` | 2, 4, 5 | Modelo permitido más cercano | `sonnet` |
| `models_by_role.<rol>` | 2, 4, 5 | Igual, rol por rol | `explorer`: `haiku`; `implementer` y `reviewer`: `sonnet`; `architect` y `security_reviewer`: `opus` |
| `parallel_agents` | 2, 4, 5 | Se recorta al máximo | 3 |
| `topology` (`auto` o `solo`) | 2, 4, 5 | Se limita a los agentes permitidos | `auto` |
| `workflow` (solo `adaptive`) | 2, 4, 5 | Se añaden los pasos obligatorios | `adaptive` |
| `tools` | 2, 4, 5 | Se quitan las no autorizadas | Vacía |
| `language` (`en` o `es`) | 2, 4, 5 | Ninguno | `en` |
| `output_format` | 2, 5 | Ninguno | `markdown` |

- **Modelo más cercano:** se ordenan `haiku`, `sonnet`, `opus`. Se toma el más alto permitido que no supere al pedido; si no hay, el más bajo permitido por encima.
- **`model` y `models_by_role` no compiten.** El primero es para la sesión principal y el segundo para los subagentes.
- Las listas se reemplazan enteras. En `models_by_role`, cada rol se resuelve por separado.
- `models_by_role.tester` y `models_by_role.documenter` son claves válidas sin efecto (`AVI-306`): el `implementer` escribe también las pruebas y la documentación.
- `topology: solo` desactiva los subagentes. Con `auto`, los limita el perfil de la tarea.
- El Orchestrator puede apartarse de una preferencia según la tarea, pero nunca de `policy`.

Sin `--task`, la sesión principal abre con el `preferences.model` efectivo: Sonnet, salvo que el perfil o el repositorio prefieran otro. Con `--task`, el Orchestrator puede elegir otro modelo permitido, excepto si la persona indicó uno para esa tarea.

### `conventions`: por identificador

- Con identificadores distintos, las convenciones se acumulan.
- Con el mismo identificador gana la capa 4, luego la 3 y luego la 2.
- Si la organización marca `locked: true`, su texto se mantiene y el resto se descarta con un aviso.
- La tarea no define convenciones; van en sus instrucciones.
- El resolver no detecta contradicciones de significado entre identificadores distintos. Eso requiere revisión humana.

## Reglas que ninguna capa puede cambiar

Estas reglas forman parte del binario. Valen también en repositorios personales y no admiten excepciones.

1. El agente no accede a producción.
2. `bypassPermissions` no se habilita.
3. El agente no recibe credenciales del host ni el socket de Docker.
4. El agente no escribe fuera del workspace autorizado.
5. El agente no lee ni modifica `~/.client-ai/` ni la configuración generada que lo controla.
6. La memoria de una organización no se lee desde otra ni desde proyectos personales, y viceversa.
7. La auditoría no se desactiva y no guarda secretos.
8. Un cambio de alto riesgo exige revisión independiente y aprobación humana.
9. Ninguna tarea termina sin el paso `verify`.

Las reglas salen de las secciones de seguridad, revisión y criterios de aceptación del diseño original (L449, L544, L904, L1576).

### Lo que la organización fija

Toda clave de `policy` en la capa 3 es un límite que el perfil, el repositorio y la tarea solo pueden estrechar. Una convención es obligatoria solo con `locked: true`.

### Excepciones corporativas (propuesta)

La única forma de ampliar un límite corporativo para un repositorio es una excepción escrita en `organizations/<id>/policy.yaml`.

- Reemplaza el valor de la capa 3 para ese proyecto y esa clave. El perfil, el repositorio y la tarea aún pueden restringirlo.
- Exige `project`, `key`, `value`, `reason`, `approved_by` y `expires`. Vale hasta el final de ese día, en hora local.
- Al vencer, vuelve la política general y se muestra un aviso.

### Alcance real de la protección

La política corporativa vive en la computadora del desarrollador, que puede editarla. El resolver evita errores y frena al agente, pero no a una persona decidida a saltarse la regla. El hash en la auditoría deja ver el cambio. Para imponerla haría falta distribución firmada o configuración administrada por la empresa.

## Esquema YAML con ejemplos

Todos los archivos empiezan con `schema_version: 1`. Los campos opcionales se omiten. Los secretos no se escriben aquí: van en el almacén de credenciales del sistema operativo.

### `config.yaml`

Solo guarda ajustes de la instalación. No admite `policy` ni `preferences`, y por eso no es una capa. `language` (`en` o `es`, por defecto `en`) es el idioma de `client-ai` fuera de un ámbito; dentro de uno rige `preferences.language` del repositorio, si no lo define la de su perfil, y si tampoco, inglés. `labels`, de versiones anteriores, se ignora: el nombre de un trabajo está en `project.label`.

```yaml
schema_version: 1
language: es
logs:
  retention_days: 90
```

### `profiles/personal.yaml`

```yaml
schema_version: 1
preferences:
  model: opus
  language: es
  output_format: markdown
  parallel_agents: 4
policy:
  limits:
    max_parallel_agents: 4
  mcp:
    allowed_servers: [github, postgres-dev]
```

### `profiles/company.yaml`

```yaml
schema_version: 1
preferences:
  model: haiku
  language: es
  output_format: markdown
```

### `organizations/company/policy.yaml`

Los cuatro archivos de la organización forman una sola capa. Cada clave pertenece a un único archivo, así que no hay precedencia entre ellos. Este contiene `organization`, `limits`, `memory`, `conventions` y `exceptions`.

```yaml
schema_version: 1
organization:
  id: company
  name: Company
  remotes:
    - github.com/company/*
policy:
  limits:
    max_parallel_agents: 2
    max_delegation_depth: 1
    max_escalations: 2
  memory:
    share_between_projects: false
conventions:
  commit-format:
    rule: Usar Conventional Commits.
    locked: true
  naming:
    rule: Usar camelCase en variables y funciones.
exceptions:
  - project: project-b
    key: models.allowed
    value: [haiku, sonnet, opus]
    reason: Migración de autenticación
    approved_by: Responsable técnico
    expires: "2027-03-31"
```

### `organizations/company/security.yaml`

Contiene `permissions`, `commands`, `workspace`, `network` y `mcp`.

```yaml
schema_version: 1
policy:
  permissions:
    read: allow
    write: allow
    execute: ask
    infrastructure: deny
    production: deny
  commands:
    deny: ["git push --force*"]
  network:
    allowed_hosts: [github.com, registry.npmjs.org]
  mcp:
    allowed_servers: [github, jira]
```

### `organizations/company/models.yaml`

Contiene `models`.

```yaml
schema_version: 1
policy:
  models:
    allowed: [haiku, sonnet]
```

### `organizations/company/workflows.yaml`

Contiene `quality` y `workflow`.

```yaml
schema_version: 1
policy:
  quality:
    tests_required: true
    review_minimum: medium
  workflow:
    required_steps: [plan, verify]
```

### `projects/my-app.yaml`

```yaml
schema_version: 1
project:
  id: my-app
  path: ~/projects/my-app
  organization: null
  repository_url: git@github.com:mi-usuario/my-app.git
policy:
  mcp:
    allowed_servers: [github]
```

### `projects/project-a.yaml`

Este archivo contradice a la empresa a propósito, para los casos de la sección siguiente.

```yaml
schema_version: 1
project:
  id: project-a
  path: ~/work/company/project-a
  organization: company
  repository_url: git@github.com:company/project-a.git
preferences:
  model: opus
  parallel_agents: 4
policy:
  limits:
    max_parallel_agents: 4
  permissions:
    execute: deny
    production: allow
  commands:
    deny: ["terraform *"]
  mcp:
    allowed_servers: [github, postgres-dev]
  quality:
    tests_required: false
conventions:
  naming:
    rule: Usar snake_case en los módulos de datos.
  commit-format:
    rule: Usar mensajes libres.
  layers:
    rule: Los controladores no acceden a la base de datos.
```

### `projects/project-b.yaml`

```yaml
schema_version: 1
project:
  id: project-b
  path: ~/work/company/project-b
  organization: company
  repository_url: git@github.com:company/project-b.git
preferences:
  model: opus
```

### Campos de identidad

| Campo | Obligatorio | Regla |
| --- | --- | --- |
| `project.id` | Sí | Igual al nombre del archivo; minúsculas, números y guiones |
| `project.path` | Sí | Ruta existente; única entre los proyectos |
| `project.organization` | Sí | Identificador existente o `null` |
| `project.repository_url` | No | Se contrasta con el remote |
| `project.label` | No | Nombre del trabajo de un repositorio con `organization: null`: letras, números y guiones, hasta 20 caracteres. No puede ser `personal` ni el identificador de una organización. Solo cambia lo que se muestra: la instancia, el perfil y la política son los personales |
| `project.artifacts` | No | `repository`: los documentos de las tareas se versionan. `local`: quedan en el repositorio sin versionar, con `/.client-ai/` en el `.gitignore`. Si falta, `start` lo pregunta con la primera tarea |
| `organization.id` | Sí | Igual al nombre de la carpeta; `personal` está reservado |
| `organization.remotes` | Sí | Al menos un patrón |

### Campos descriptivos del proyecto

Son opcionales y viven en `projects/<id>.yaml`. Describen el repositorio (L269), no conceden permisos y no pasan por la fusión de capas.

| Campo | Tipo | Regla |
| --- | --- | --- |
| `project.type` | Texto | Por ejemplo, `backend`, `frontend` o `database` |
| `project.language` | Texto | Lenguaje principal |
| `project.database` | Texto | Motor de base de datos |
| `project.default_branch` | Texto | Si falta, se usa la que indique Git |
| `project.risk` | `low`, `medium`, `high` | Dato para clasificar tareas; no reduce la revisión exigida |
| `project.depends_on` | Lista de `project.id` | Solo proyectos registrados del mismo ámbito; otro valor es `CFG-003` |
| `project.test_command` | Texto | Lo ejecuta `workflow verify`, sin shell; con `permissions.execute: deny` no se ejecuta |

```yaml
project:
  id: project-a
  path: ~/work/company/project-a
  organization: company
  type: backend
  language: java
  database: oracle
  default_branch: main
  risk: high
  depends_on: [project-b]
  test_command: mvn test
```

Una dependencia informa al agente, pero no autoriza a modificar el otro repositorio.

## Conflictos resueltos

Los casos usan los archivos anteriores, con fecha 21 de diciembre de 2026. Un guion indica que la capa no define la clave.

### `project-a`: la empresa contra el repositorio

| Clave | Perfil | Organización | Repositorio | Resultado |
| --- | --- | --- | --- | --- |
| Modelo preferido | `haiku` | Permite `haiku`, `sonnet` | `opus` | `sonnet` |
| Máximo de agentes en paralelo | - | 2 | 4 | 2 |
| Agentes preferidos | - | Máximo 2 | 4 | 2 |
| `permissions.execute` | - | `ask` | `deny` | `deny` |
| `permissions.production` | - | `deny` | `allow` | `deny` |
| `tests_required` | - | `true` | `false` | `true` |
| `mcp.allowed_servers` | - | `github`, `jira` | `github`, `postgres-dev` | `github` |
| `commands.deny` | - | `git push --force*` | `terraform *` | Ambos |
| Convención `commit-format` | - | Bloqueada | Mensajes libres | La de la empresa |
| Convención `naming` | - | camelCase | snake\_case | snake\_case |
| Convención `layers` | - | - | Definida | Se añade |

En el modelo, la capa 4 gana a la 2, así que se pide `opus`. Como no está autorizado, se usa el permitido más alto por debajo: `sonnet`, no el `haiku` del perfil.

### La tarea contra el resto

| Proyecto | La tarea pide | Resultado | Motivo |
| --- | --- | --- | --- |
| `project-a` | Modelo `haiku` | `haiku` | La capa 5 gana y el modelo está permitido |
| `project-a` | Modelo `opus` | `sonnet`, con aviso | No autorizado por la empresa |
| `project-a` | Máximo 1 agente | 1 | Restringe más |
| `project-a` | Máximo 4 agentes | 2, con aviso | No puede ampliar |
| `project-a` | `execute: allow` | `deny`, con aviso | El repositorio lo prohíbe |
| `my-app` | Máximo 6 agentes | 4, con aviso | El perfil personal fija 4 |

### `my-app`: repositorio personal

- **Modelo:** `opus`, por el perfil. No hay organización que lo limite.
- **Agentes en paralelo:** 4. El perfil supera el valor inicial de 3 porque no es un techo.
- **Servidores MCP:** solo `github`, que es lo que permiten a la vez el perfil y el proyecto.
- **Producción:** `deny`, por regla fija.

### `project-b`: excepción con vencimiento

- Hasta el 31 de marzo de 2027 se usa `opus`, porque la excepción amplía los modelos permitidos.
- Desde el 1 de abril vuelve a `sonnet`, con el aviso de excepción vencida.
- Los demás límites de la empresa no cambian. Por ejemplo, el máximo sigue en 2 agentes.

### Casos que no se pueden resolver o quedan en silencio

- **Sin modelo posible.** `project-b` define `models.allowed: [opus]` y la excepción ya venció. La intersección con `haiku` y `sonnet` queda vacía, y la sesión no inicia (`POL-102`).
- **La empresa no dice nada.** Si `security.yaml` omite `network`, rige el valor inicial: ningún host externo. El repositorio no puede abrir uno por su cuenta.

### Explicación que ve el usuario

```
Modelo: sonnet

  Pedido:     opus     projects/project-a.yaml
  Descartado: haiku    profiles/company.yaml (menor precedencia)
  Límite:     haiku, sonnet    organizations/company/models.yaml
  Ajuste:     opus no está autorizado; se usa el permitido más cercano
```

## Errores y avisos de validación

Un error impide iniciar la sesión; un aviso no. `client-ai config validate` revisa todos los archivos y muestra todos los problemas a la vez. `start` revisa solo los que aplican al repositorio.

### Errores

| Código | Cuándo ocurre | Qué indica el mensaje |
| --- | --- | --- |
| `CFG-001` | El YAML no se puede leer | Archivo, línea y columna |
| `CFG-002` | Clave desconocida | La clave válida más parecida |
| `CFG-003` | Tipo, valor o nulo no admitido | Los valores aceptados |
| `CFG-004` | Clave en una capa o archivo que no la admite | Dónde debe ir |
| `CFG-005` | Clave o identificador repetido | Las dos ubicaciones |
| `CFG-006` | `schema_version` ausente o no compatible | Las versiones compatibles |
| `CFG-007` | Parece haber un secreto en el archivo | La clave, sin mostrar el valor |
| `CFG-008` | Falta un campo obligatorio | El campo |
| `POL-101` | La organización del proyecto no existe | Las organizaciones registradas |
| `POL-102` | Ningún modelo queda autorizado | Las listas que chocan y sus archivos |
| `POL-103` | Excepción incompleta, sobre un proyecto ajeno o contra una regla fija | El campo o la regla |
| `ID-201` | El remote no coincide con el registro y no hay confirmación | Ambos valores |
| `ID-202` | Repositorio sin registrar | El comando para registrarlo |
| `ID-203` | Proyecto personal con remote de una organización | La organización detectada |
| `ID-204` | La tarea mezcla ámbitos | Los proyectos y sus ámbitos |

### Avisos

| Código | Cuándo ocurre |
| --- | --- |
| `AVI-301` | Una capa intentó ampliar un límite y su valor se descartó |
| `AVI-302` | Una preferencia se ajustó a la política |
| `AVI-303` | Una excepción está vencida |
| `AVI-304` | Se descartó una convención por estar bloqueada |
| `AVI-305` | La configuración de Claude Code del repositorio es más amplia que la política |
| `AVI-306` | `models_by_role` define `tester` o `documenter`, que no tienen efecto |

Ejemplo de mensaje:

```
ERROR CFG-002  ~/.client-ai/projects/project-a.yaml:10:5
  Clave desconocida: policy.limits.max_paralel_agents
  ¿Quisiste decir max_parallel_agents?
  La sesión no se inició.
```

No existe un modo que ignore errores: una política mal escrita no puede tratarse como una política ausente.

## Convivencia con Claude Code

Client AI entrega a Claude Code una configuración generada para cada sesión. No modifica `~/.claude/` ni los archivos del repositorio.

- **`CLAUDE.md` del repositorio:** se respeta como instrucciones. No es una capa y no puede ampliar permisos.
- **`.claude/settings.json` del repositorio:** sus prohibiciones se conservan. Un permiso más amplio que la política provoca `AVI-305`, y prevalece la política.
- **Agentes y skills del repositorio:** se conservan, con los modelos y herramientas que la política permite.
- **Aplicación:** los límites se imponen con permisos, hooks y sandbox. El texto del prompt no es un control.
- **Durante la sesión:** la configuración efectiva queda fija. Un cambio en los archivos se aplica en la sesión siguiente.

**Por verificar:** cómo combina Claude Code los permisos de sesión, usuario y repositorio. No se pudo consultar su documentación para este documento, y hay que comprobarlo con la versión que se fije antes de construir el Claude Adapter.

### Relación con el Orchestrator

El bloque `orchestrator` del diseño original (L1309) se reparte así:

| Clave original | Destino |
| --- | --- |
| `defaults.model`, `defaults.topology` | `preferences.model`, `preferences.topology` |
| `models.<rol>` | `preferences.models_by_role.<rol>` |
| `delegation.max_parallel_agents`, `delegation.max_delegation_depth` | `policy.limits`, con el mismo nombre |
| `escalation.max_escalations` | `policy.limits.max_escalations` |
| `routing`, `escalation.require_reason` | Valores internos del Orchestrator; las capas no los cambian en la v1 |

## Estructura única de `~/.client-ai/`

La base es la segunda estructura del diseño original (L1879), porque separa organizaciones y perfiles. De la primera (L722) se conservan las carpetas operativas. Coincide con la [especificación consolidada](https://claude.ai/artifact/Nf5Xi1oFh48okkAda7u47E).

```
~/.client-ai/
├── config.yaml
├── profiles/
│   ├── personal.yaml
│   └── company.yaml
├── organizations/
│   └── company/
│       ├── policy.yaml
│       ├── security.yaml
│       ├── models.yaml
│       └── workflows.yaml
├── projects/
│   ├── my-app.yaml
│   ├── project-a.yaml
│   └── project-b.yaml
├── skills/
├── memory/
│   ├── personal/
│   │   └── projects/my-app/
│   └── organizations/company/
│       ├── shared/
│       └── projects/project-a/
├── work/
│   ├── personal/
│   └── organizations/company/
├── data/
│   ├── client-ai.db
│   └── backups/
├── logs/
└── cache/
```

| Antes | Ahora | Motivo |
| --- | --- | --- |
| `config/client.yaml` (L722) | `organizations/<id>/policy.yaml` | Admite más de una organización |
| `config/projects.yaml` (L722) | `projects/<id>.yaml` | Un error en un proyecto no afecta a los demás |
| `config/security.yaml` (L722) | `organizations/<id>/security.yaml` | La seguridad depende de cada organización |
| `memory/client/` (L722) | `memory/organizations/<id>/shared/` | Aísla la memoria por organización |
| `memory/projects/` (L722) | `projects/` dentro de cada ámbito de `memory/` | Igual |
| `work/tasks/` (L722) | `work/personal/` y `work/organizations/<id>/` | Igual |
| `database/client-ai.db` (L1879) | `data/client-ai.db` | Mantiene juntos la base y sus backups |

## Lugar en el roadmap

El Policy Resolver ocupa la semana 3 del plan de 11 semanas que Mario eligió el 21 de diciembre de 2026. El plan de 10 semanas (L1558) no lo incluía. Va antes del Claude Adapter porque este necesita la política efectiva para generar cada sesión.

| Semana | Fase | Qué entra de este documento |
| --- | --- | --- |
| 1 | Foundation y CLI | Estructura de carpetas, esquema, lectura y validación de los archivos, registro de proyectos |
| 3 | Perfiles y Policy Resolver | Identificación, fusión, reglas fijas, excepciones y explicación |
| 4 | Claude Adapter | Traducción a permisos y hooks; avisos sobre `.claude/settings.json` |
| 5 y 6 | Orquestador | Uso de modelos permitidos, límites y preferencias |
| 7 | Memoria | Aislamiento por ámbito |
| 10 | Seguridad | Pruebas de evasión y de cambios en la política |

La fase de la semana 3 se cierra cuando los casos de la sección de conflictos pasan como pruebas automáticas en los tres sistemas.

## Decisiones y supuestos

### Confirmado por Mario

- La primera versión cubre el ámbito personal y una empresa.
- La base se construye antes que el orquestador, en 11 semanas.

### Por confirmar

- [ ] ¿Puede la empresa conceder excepciones con vencimiento por repositorio? Propuesta: sí. Sin ellas, ampliar un límite obliga a cambiarlo para todos.
- [ ] Si una tarea pide un modelo no autorizado, ¿se ajusta o se detiene? Propuesta: se ajusta con un aviso, igual que en las demás capas.
- [ ] ¿Quién escribe la política de la empresa y cómo llega a cada computadora? Propuesta para la v1: archivos copiados a mano.
- [ ] ¿Debe existir un límite de consumo por empresa? Queda fuera del esquema hasta que el diseño del Orchestrator defina la unidad.

### Supuestos

El diseño original no dice nada sobre estos puntos; son propuestas:

- Los nombres de las claves, los códigos de error y la separación entre `policy` y `preferences`.
- Los valores iniciales de `permissions.execute`, `tests_required`, `review_minimum`, `language` y `output_format`.
- El perfil se deduce de la organización.
- La organización fija límites y convenciones, no preferencias.
- `locked` decide qué convenciones corporativas son obligatorias, porque un programa no puede juzgar si dos textos se contradicen.
- El comando y la carpeta conservan el nombre `client-ai`, aunque el proyecto se llame sdc-cli.

Un punto depende de una decisión aún abierta en la [especificación consolidada](https://claude.ai/artifact/Nf5Xi1oFh48okkAda7u47E): el nombre del producto.
