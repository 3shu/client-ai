# Especificación de Client AI (sdc-cli)

Copia del 21 de diciembre de 2026.

Client AI 1.0 se construye en Go, con un ámbito personal y una organización aislados, y su MVP piloto llega en unas 11 semanas. Este documento reemplaza a `sdc-cli.md` como referencia de diseño.

## Decisiones

Mario confirmó las tres decisiones que cambian el alcance el 21 de diciembre de 2026. Todo lo demás es una propuesta, aunque el texto la redacte como regla.

### Confirmadas

| Tema | Decisión |
| --- | --- |
| Ámbitos | Personal y una empresa, aislados desde el inicio |
| Instalación | `go install` en el MVP piloto; binarios en la versión 1.0 |
| Orden y plazo | Base, luego orquestador, en 11 semanas |

### Por confirmar

1. **Security Reviewer:** usa Opus y baja a Sonnet si la política no permite Opus. Solo interviene en tareas de riesgo alto.
2. **Artefactos de trabajo:** se versionan dentro de cada repositorio. La alternativa es guardarlos en `~/.client-ai/` por defecto, útil si la empresa no quiere esos archivos en su Git.
3. **Modelo principal:** solo se elige automáticamente con `client-ai start --task "…"`. Sin `--task`, la sesión abre en el modelo preferido del repositorio o del perfil, o en Sonnet si no hay ninguno, y solo varían los subagentes.
4. **Nombre:** el producto y el comando son Client AI y `client-ai`, como en el diseño original. El proyecto se llama sdc-cli, así que falta elegir uno antes de publicar el módulo de Go.

## Producto y alcance

Client AI es una CLI local en Go que prepara, limita y registra sesiones de Claude Code sobre varios repositorios. Claude Code sigue razonando, usando herramientas y escribiendo código; Client AI le aporta contexto, políticas, memoria, asignación de modelos y evidencia.

Objetivos:

- Reducir el tiempo para entender un sistema existente.
- Mantener la continuidad entre sesiones.
- Estandarizar cómo se implementan y verifican los cambios.
- Reducir el riesgo de errores y de fuga de información.

### Hitos

Cada requisito de este documento pertenece a uno de estos tres hitos.

| Hito | Contenido | Instalación |
| --- | --- | --- |
| Foundation MVP | `init`, `project add`, `doctor` y `start`, con políticas efectivas, seguridad básica y resumen de sesión | `go install` |
| MVP piloto | Todos los módulos, probados en un proyecto real | `go install` |
| Versión 1.0 | El piloto corregido, con binarios e instaladores | Sin Go ni Node.js |

### Términos

- **Organización:** la empresa o el cliente dueño de un conjunto de repositorios. Es la frontera de aislamiento.
- **Proyecto:** un repositorio registrado. Pertenece a una organización o al ámbito personal, nunca a ambos.
- **Perfil:** las preferencias que se aplican a un proyecto. Hay dos: `personal` y `company`.
- **Tarea:** un trabajo de ingeniería. Puede abarcar varios proyectos de la misma organización.

### Dentro del alcance

- Ámbito personal y una organización, aislados entre sí, con varios repositorios cada uno.
- macOS, Linux y Windows.
- Claude Code como único agente, con modelos Haiku, Sonnet y Opus.

### Fuera del alcance

- Dashboard, servidor central y sincronización en la nube.
- Otros agentes, frameworks de agentes y embeddings.
- Redis, PostgreSQL y Kubernetes.
- Operaciones en producción y aprobación automática de despliegues.
- Más de una organización en uso. El modelo de datos la admite, pero su validación queda para después de la 1.0.

## Arquitectura

Client AI calcula primero qué está permitido y solo después decide cómo trabajar.

*Diagram: La política se resuelve antes de que Claude Code empiece (Módulos de Client AI y recorrido de una sesión)*

CLI · Comandos, estado y diagnóstico\
Registro de proyectos · Identifica el repositorio, · su perfil y su organización\
Policy Resolver · Combina los cinco niveles y · produce la política efectiva\
Orquestador · Elige topología, modelos · y presupuesto\
Memoria y skills · Aportan solo el conocimiento autorizado para el proyecto\
Claude Adapter · Genera la configuración · e inicia la sesión\
Workflow y revisión · Guardan el estado, los artefactos, los hallazgos y la evidencia\
Claude Code · Razona, usa herramientas · y escribe código\
Seguridad y auditoría, en todas las capas · Permisos, sandbox, protección de secretos y registro de acciones\
Infraestructura local, base de todas las capas · SQLite, Markdown, Git y adaptadores para macOS, Linux y Windows

### Estructura del código

El repositorio del producto nunca contiene datos de una organización.

```
client-ai/
├── cmd/client-ai/
├── internal/
│   ├── cli/
│   ├── core/            # arranque y configuración
│   ├── organization/
│   ├── project/         # registro, detección y dependencias
│   ├── policy/          # Policy Resolver
│   ├── orchestrator/    # classifier, router, planner, delegation, models, budget, evaluator
│   ├── session/
│   ├── context/
│   ├── memory/
│   ├── workflow/
│   ├── skills/
│   ├── review/
│   ├── security/        # permissions, sandbox, secrets, audit
│   ├── claude/          # adapter, launcher, hooks, agents, settings
│   ├── platform/        # macos, linux, windows
│   └── storage/         # sqlite con migraciones, filesystem
├── templates/           # claude, agents, skills, workflow
├── configs/             # default, models, routing, security
├── packaging/           # desde la versión 1.0
├── tests/               # unit, integration, security, orchestrator, platform
├── docs/
├── go.mod
└── Makefile
```

El router de topología, el de modelos, el presupuesto y el evaluador son componentes separados. El orquestador consume la política efectiva, pero no puede cambiarla.

## Perfiles y políticas

Las políticas de la organización fijan límites que nadie puede ampliar; dentro de ellos, cada repositorio decide cómo se desarrolla.

### Niveles de configuración

1. **Defaults de Client AI:** valores técnicos iniciales.
2. **Perfil:** preferencias como modelo, idioma y formato de salida.
3. **Organización:** seguridad, modelos autorizados, permisos y workflows obligatorios. El ámbito personal no tiene este nivel.
4. **Repositorio:** arquitectura, convenciones, pruebas y reglas de negocio.
5. **Tarea o sesión:** instrucciones del trabajo actual.

### Reglas del Policy Resolver

- En **preferencias**, gana el nivel más específico: la tarea sobre el repositorio, el repositorio sobre el perfil y el perfil sobre los defaults.
- En **restricciones**, gana siempre la más estricta, venga del nivel que venga.
- Un repositorio puede añadir restricciones, pero no relajar las de la organización.
- Una tarea nunca modifica una política de seguridad.

| Regla | Organización | Repositorio | Resultado |
| --- | --- | --- | --- |
| Modelo | Permite Haiku y Sonnet | Prefiere Opus | Sonnet |
| Producción | Prohibida | Permitida | Prohibida |
| Pruebas | Obligatorias | No requeridas | Obligatorias |
| Subagentes en paralelo | Máximo 2 | Máximo 4 | Máximo 2 |
| Convención de código | Estándar corporativo | Convención propia | La propia, salvo que la corporativa esté bloqueada |

Cuando el modelo preferido no está autorizado, se usa el autorizado más cercano en capacidad. Client AI muestra cada decisión con la regla y el archivo que la causaron.

### Identificación del repositorio

Client AI contrasta tres datos: la ruta, el remote de Git y el registro local. Si no coinciden, pide confirmación y no inicia la sesión hasta tenerla. Un repositorio sin registrar tampoco inicia: primero hay que ejecutar `client-ai project add`.

El perfil se deduce de la organización. El registro guarda además el tipo, el lenguaje, la rama principal, el riesgo, las dependencias y el comando de pruebas de cada proyecto.

```yaml
# ~/.client-ai/projects/project-a.yaml
schema_version: 1
project:
  id: project-a
  path: ~/work/company/project-a
  repository_url: git@github.com:company/project-a.git
  organization: company    # null en proyectos personales
  artifacts: repository    # repository | local
```

El esquema de claves, las reglas de fusión y los errores están en [Policy Resolver y configuración por capas](https://claude.ai/artifact/Sw4tdgKQWd3xDav5rbxrFX).

## Orquestador

El orquestador decide cuántos agentes trabajan y con qué modelo, siempre dentro de la política efectiva.

### Clasificación

Cada tarea se puntúa de 1 a 5 en seis dimensiones: complejidad, incertidumbre, riesgo, alcance, independencia de las partes y dificultad de verificación. La suma no decide por sí sola: un riesgo de 4 o 5 exige un revisor independiente aunque el resto sea bajo.

La clasificación ocurre en uno de dos momentos:

- **Antes de abrir Claude Code,** con `client-ai start --task "…"`. El orquestador elige también el modelo de la sesión principal.
- **Dentro de la sesión,** cuando se inicia con `client-ai start` a secas. La sesión principal abre en el modelo preferido que permita la política efectiva, Sonnet por defecto, y el hook `UserPromptSubmit` clasifica la solicitud con reglas deterministas y añade la estrategia al contexto. Solo cambia el modelo de los subagentes.

### Topología

| Estrategia | Cuándo se usa |
| --- | --- |
| Solo | Tarea pequeña y entendida |
| Explorar + principal | Hay que investigar antes de implementar |
| Principal + workers en paralelo | Existen unidades independientes |
| Principal + workers + revisor | Trabajo complejo o de alto riesgo |

Se delega por una razón concreta: la investigación no cabe en el contexto, hay unidades independientes o hace falta verificación especializada. El número de archivos, el tamaño aparente y el precio del modelo no bastan. Dos workers nunca editan los mismos archivos a la vez; cuando trabajan en paralelo, cada uno usa su propio Git worktree.

### Modelos por rol

| Rol | Modelo inicial | Alternativa |
| --- | --- | --- |
| Explorer | Haiku | Sonnet |
| Documenter | Haiku | Sonnet |
| Tester | Haiku | Sonnet |
| Implementer | Sonnet | Opus |
| Reviewer | Sonnet | Opus |
| Architect | Opus | Sonnet |
| Security Reviewer | Opus | Sonnet |

La alternativa se usa al escalar o cuando la política no autoriza el modelo inicial. El Security Reviewer solo interviene en tareas de riesgo 4 o 5, así que usar Opus afecta a pocas tareas.

Haiku puede describir lo que el código hace. La documentación técnica la prepara o valida Sonnet, y una decisión de arquitectura o regla de negocio solo queda confirmada cuando la valida una persona.

### Configuración inicial

Los límites van en `policy`, donde gana el más estricto, y los modelos en `preferences`, donde gana el nivel más específico.

```yaml
preferences:
  model: sonnet
  topology: auto
  models_by_role:
    explorer: haiku
    documenter: haiku
    tester: haiku
    implementer: sonnet
    reviewer: sonnet
    architect: opus
    security_reviewer: opus
policy:
  limits:
    max_parallel_agents: 3
    max_delegation_depth: 1
    max_escalations: 2
```

El enrutamiento inicial es interno del orquestador y solo elige el modelo principal con `--task`: una tarea pequeña usa Haiku sin subagentes, una mediana Sonnet y una compleja Opus. Todo escalamiento registra su motivo.

### Presupuesto y escalamiento

Cada tarea tiene un perfil de consumo configurable: bajo, medio, alto o crítico. El sistema estima el costo antes de ejecutar y registra el real cuando Claude Code lo informa. Al llegar al límite o a dos escalamientos, se detiene y pide una decisión.

## Claude Code y comandos

Client AI usa los mecanismos nativos de Claude Code y le pasa la configuración por sesión, sin tocar `~/.claude`.

### Instancias de Claude Code

Client AI funciona con dos instancias: la personal, que se abre con `claude`, y la de trabajo, que se abre con `claude-sdc`. Mario lo pidió el 21 de diciembre de 2026; el diseño que sigue es una propuesta.

Cada ámbito usa una sola instancia, elegida por el registro del proyecto y no por el comando que el desarrollador recuerde:

```yaml
# ~/.client-ai/config.yaml
claude:
  instances:
    personal:
      executable: claude
    work:
      executable: claude
      config_dir: /ruta/absoluta/de/claude-sdc
  scopes:
    personal: personal     # ámbito: instancia
    sdc: work              # organización: instancia
```

- **Sin alias:** un programa en Go no puede ejecutar un alias o una función de la shell. Se guarda lo que `claude-sdc` hace por dentro: el ejecutable y su `CLAUDE_CONFIG_DIR`, siempre con ruta absoluta.
- **Entorno limpio:** al abrir la instancia personal se elimina cualquier `CLAUDE_CONFIG_DIR` heredado.
- **Sin sustituciones:** si la instancia de un ámbito falta o no tiene sesión iniciada, `start` se detiene. Nunca usa la otra.
- **Comprobación:** `doctor` ejecuta `claude auth status` en cada instancia y compara el directorio de configuración que informa con el registrado.

Client AI no modifica el directorio de configuración de ninguna de las dos.

### Inicio de sesión

1. Detectar el repositorio y resolver proyecto, perfil y organización.
2. Validar la configuración y calcular la política efectiva.
3. Ejecutar el control de seguridad previo.
4. Recuperar la memoria autorizada.
5. Clasificar la tarea, si se indicó con `--task`.
6. Generar la configuración de la sesión.
7. Registrar la sesión e iniciar Claude Code.
8. Al cerrar, guardar el resumen y la evidencia.

### Reparto de responsabilidades

| Mecanismo | Uso en Client AI |
| --- | --- |
| `CLAUDE.md` | Se respeta el del repositorio; Client AI añade su contexto aparte |
| Settings | Permisos y hooks de la sesión |
| Skills | Procedimientos especializados |
| Subagentes | Roles del orquestador, con su modelo y herramientas |
| MCP | Solo servidores y herramientas permitidos |
| Sandbox | Límites de archivos y red |

Si el repositorio ya define agentes, skills o settings, se conservan. Los conflictos con la política se muestran antes de iniciar.

### Hooks

| Hook | Función |
| --- | --- |
| `SessionStart` | Cargar contexto y política efectiva |
| `UserPromptSubmit` | Clasificar la solicitud y registrarla sin secretos |
| `PreToolUse` | Validar cada acción |
| `PostToolUse` | Registrar resultados |
| `PermissionRequest` | Aplicar la política de aprobación |
| `Stop` | Detectar trabajo incompleto |
| `SessionEnd` | Guardar el resumen y cerrar |

Los hooks son pequeños y deterministas. Si falla un hook que protege, la acción se bloquea; si falla uno que solo registra, la sesión sigue y queda un aviso.

### Comandos

```
client-ai init | doctor | status
client-ai start [--task "…"]
client-ai project   add | list | info
client-ai session   list | show
client-ai memory    search | add | consolidate
client-ai workflow  explore | propose | plan | apply | verify
client-ai review
client-ai security  check | audit | policy
client-ai config    show | validate
```

`workflow verify` ejecuta las pruebas del proyecto y reúne la evidencia. `init` crea la configuración local y, si se indica, la organización.

## Memoria y datos

SQLite guarda el estado estructurado y Markdown los textos; ningún dato de un ámbito es visible desde otro.

### Memoria

Cada entrada tiene un **ámbito**, que dice quién puede verla, y un **tipo**, que dice qué contiene.

- **Ámbitos:** personal u organización, proyecto, tarea y sesión.
- **Tipos:** regla, arquitectura, decisión y estado de trabajo.

Claude propone memorias; el motor las clasifica, comprueba su origen y confidencialidad, y las deja como candidatas. Las reglas y decisiones pasan a confirmadas solo cuando una persona las aprueba con `client-ai memory consolidate`. Las conversaciones completas no se guardan.

La búsqueda usa SQLite FTS5 con filtro obligatorio por ámbito, etiquetas, relevancia, antigüedad y procedencia.

### Directorio local

En Windows, `~` equivale a `%USERPROFILE%`.

```
~/.client-ai/
├── config.yaml
├── profiles/
│   ├── personal.yaml
│   └── company.yaml
├── organizations/
│   └── <org>/
│       ├── policy.yaml
│       ├── security.yaml
│       ├── models.yaml
│       └── workflows.yaml
├── projects/
│   └── <proyecto>.yaml
├── skills/
├── memory/
│   ├── personal/
│   │   └── projects/<proyecto>/
│   └── organizations/<org>/
│       ├── shared/
│       └── projects/<proyecto>/
├── work/                  # artefactos con artifacts: local
│   ├── personal/
│   └── organizations/<org>/
├── data/
│   ├── client-ai.db
│   └── backups/           # cifrados
├── logs/
└── cache/
```

Aquí no se guardan credenciales. El agente no puede leer ni escribir este directorio directamente: solo recibe lo que Client AI le entrega.

### Artefactos de trabajo

Los documentos de una tarea viven en `.client-ai/work/<tarea>/` dentro del repositorio y se versionan con él. Van a `~/.client-ai/work/` en dos casos: cuando el proyecto declara `artifacts: local` y cuando la tarea abarca varios repositorios. Nunca contienen secretos ni memoria privada.

### Tablas

| Grupo | Tablas |
| --- | --- |
| Identidad | `organizations`, `projects`, `project_dependencies` |
| Trabajo | `sessions`, `tasks`, `task_projects`, `workflow_states` |
| Orquestación | `agent_runs` (rol, modelo, motivo y consumo) |
| Conocimiento | `memory_entries`, `decisions`, `skills` |
| Calidad | `reviews`, `findings` |
| Auditoría | `audit_events` |

Toda fila con datos de trabajo lleva su ámbito. Una organización vacía significa ámbito personal, nunca acceso global.

## Workflow, skills y revisión

El proceso crece con la tarea: un cambio trivial no genera documentos y uno de alto riesgo exige revisión independiente y aprobación humana.

### Flujos

| Tipo de tarea | Flujo |
| --- | --- |
| Corrección pequeña | Explorar → implementar → verificar |
| Bug complejo | Explorar → diagnosticar → planificar → implementar → verificar |
| Funcionalidad nueva | Explorar → propuesta → especificación → diseño → tareas → implementar → verificar |
| Refactoring | Explorar → análisis de impacto → plan → implementar → pruebas de regresión |
| Investigación | Explorar → hallazgos → informe |

Los trabajos importantes producen `proposal.md`, `specification.md`, `design.md`, `tasks.md`, `evidence.md` y `summary.md`, según el flujo. El estado queda en SQLite para poder retomar una tarea interrumpida.

Si una tarea afecta a varios repositorios, cada uno necesita su propia autorización y registra sus propios cambios.

### Skills

El catálogo inicial es pequeño:

- **Ingeniería:** exploración, implementación, refactoring y documentación.
- **Calidad:** pruebas, code review y análisis de regresión.
- **Arquitectura:** análisis, diseño de API y diseño de base de datos.
- **Seguridad:** código seguro, auditoría de dependencias y detección de secretos.
- **Propias de la organización:** reglas de negocio, estándares y convenciones de base de datos.

### Revisión

1. Congelar los cambios candidatos y registrar su hash.
2. Analizar el diff y revisar según el riesgo.
3. Registrar hallazgos y evidencia.
4. Permitir una corrección controlada, que genera un hash nuevo.
5. Emitir el reporte final.

| Riesgo | Revisión |
| --- | --- |
| Bajo (1 o 2) | Estructura y pruebas básicas |
| Medio (3) | Calidad, seguridad y regresión |
| Alto (4 o 5) | Reviewer y Security Reviewer independientes, y aprobación humana |

Ninguna tarea termina sin evidencia de verificación.

## Seguridad

La seguridad no depende de que Claude siga instrucciones: todo se deniega salvo lo que la política permite. La protección básica existe desde la semana 1 y se endurece y valida en la semana 10.

### Niveles de autorización

| Nivel | Ámbito | Tratamiento |
| --- | --- | --- |
| 1. Lectura | Repositorio autorizado | Automática |
| 2. Escritura | Workspace autorizado | Permitida dentro del límite |
| 3. Ejecución | Comandos, scripts, instalaciones y pruebas | Según la política |
| 4. Infraestructura | SSH, redes externas y servicios remotos | Aprobación humana en cada caso |
| 5. Producción | Cualquier operación | Prohibida, sin credenciales ni herramientas |

### Amenazas y controles

| Amenaza | Control |
| --- | --- |
| Prompt injection en archivos | Sandbox, permisos y validación |
| Lectura de credenciales | Reglas de denegación y aislamiento de archivos |
| Exfiltración de código | Lista de destinos de red permitidos |
| Cambios en otros repositorios | Workspace autorizado por tarea |
| Comandos destructivos | Política de ejecución y `PreToolUse` |
| MCP malicioso | Lista permitida de servidores y herramientas |
| Manipulación de auditoría | Registro que solo admite añadir y directorio inaccesible para el agente |
| Fuga de memoria entre ámbitos | Filtro obligatorio y directorio inaccesible para el agente |

El registro de auditoría protege frente al agente, no frente al dueño del equipo, que siempre puede modificar sus propios archivos.

### Reglas fijas

- `bypassPermissions` no se habilita.
- El socket de Docker no se monta, y las credenciales del host no se exponen.
- Los secretos viven en el almacén del sistema operativo.
- Los logs no guardan tokens ni secretos y tienen retención configurable.
- Las versiones de Claude Code, Client AI, skills y MCP se fijan; actualizar no cambia las políticas.
- Un hook rechaza acciones dentro de Claude Code, pero no sustituye al sandbox del sistema operativo.

**Ejecución local no significa que los datos se queden en el equipo.** Claude Code envía código, prompts y contexto al proveedor del modelo. Antes del piloto con código de una empresa hay que revisar el contrato, la retención y la cuenta que se usará.

## Plataformas e instalación

El mismo código en Go funciona en los tres sistemas; las diferencias quedan detrás de interfaces en `internal/platform`.

| Componente | macOS | Linux | Windows |
| --- | --- | --- | --- |
| Arquitecturas | ARM64, AMD64 | ARM64, AMD64 | AMD64; ARM64 sujeto a validación |
| Sandbox | Claude Code y Seatbelt | Claude Code y aislamiento de Linux | Por validar |
| Secretos | Keychain | Secret Service | Credential Manager |
| Procesos | Señales Unix | Señales Unix | Gestión de procesos de Windows |

Donde el sandbox no esté disponible, `doctor` lo informa y `start` no permite ejecución automática de comandos: cada uno requiere aprobación.

### Tecnologías

- **Go** para todo el producto, con **Cobra** en la CLI y **Bubble Tea** en el shell propio, que abre `client-ai` sin argumentos (`docs/plan-client-shell.md`).
- **SQLite** mediante `modernc.org/sqlite`, que evita CGO, con FTS5.
- **YAML** para configuración, **Markdown** para documentos y **Go templates** para generar archivos.
- **Docker** como aislamiento opcional, nunca como requisito.

### Requisitos por hito

| Requisito | Foundation MVP y piloto | Versión 1.0 |
| --- | --- | --- |
| Go | Sí, para `go install` | No |
| Node.js | No lo usa Client AI; solo si lo exige la forma de instalar Claude Code | Igual |
| Claude Code, autenticado | Sí | Sí |
| Git | Sí | Sí |

```
go install <módulo>/cmd/client-ai@latest
client-ai doctor
client-ai init
client-ai project add /ruta/al/repositorio
client-ai start
```

La versión 1.0 añade binarios en GitHub Releases, Homebrew, Scoop, WinGet, DEB y RPM. La distribución interna de binarios firmados queda para una fase empresarial posterior.

`doctor` comprueba el sistema operativo, Claude Code y su autenticación, Git, los directorios, SQLite y el sandbox. Comprueba Go solo si se instaló desde código.

## Orden de construcción

El MVP piloto se construye en unas 11 semanas: primero una base usable y después el orquestador. Es una estimación para una persona con dedicación importante, no una fecha comprometida.

| Semana | Fase | Entregable |
| --- | --- | --- |
| 1 | Foundation y CLI | Comandos base, registro, SQLite y permisos por defecto |
| 2 | Multiplataforma | Interfaces por sistema e integración continua en los tres |
| 3 | Perfiles y Policy Resolver | Política efectiva explicable, `personal` y `company` aislados |
| 4 | Claude Adapter | Sesiones controladas y resumen al cerrar. **Cierra el Foundation MVP** |
| 5 y 6 | Orquestador | Clasificación, topología, modelos por rol y presupuesto |
| 7 | Memoria | Candidatas, confirmación y búsqueda FTS5 |
| 8 | Workflow | Flujos adaptativos y tareas que se retoman |
| 9 | Skills y revisión | Catálogo inicial y revisión según el riesgo |
| 10 | Seguridad | Endurecimiento y pruebas de evasión en cada sistema |
| 11 | Integración y piloto | **MVP piloto** en un proyecto real |

En la semana 4, la memoria se limita a guardar el resumen de una sesión y cargar el último en la siguiente. El orquestador de las semanas 5 y 6 usa plantillas básicas de cada rol; las skills completas llegan en la semana 9.

Los binarios e instaladores de la versión 1.0 empiezan después del piloto y no están estimados.

## Criterios de aceptación

Un hito se cierra cuando pasan todas sus pruebas y las de los hitos anteriores.

### Foundation MVP

- `doctor`, `init`, `project add` y `start` se comportan igual en los tres sistemas.
- Una sesión inicia con la política efectiva y Client AI explica de dónde sale cada regla.
- La sesión siguiente recibe el resumen de la anterior.
- `~/.claude` y los archivos del repositorio quedan intactos.
- Una discrepancia entre ruta, remote y registro impide iniciar sin confirmación.
- Un proyecto personal abre siempre la instancia personal y uno de la organización, la de trabajo; si falta la suya, no inicia.

### MVP piloto: funcionamiento

- Una tarea pequeña no crea subagentes; una compleja puede crear varios, con modelos distintos y en paralelo.
- El sistema escala con un motivo registrado y se detiene en el límite.
- El modelo y el consumo de cada agente quedan registrados.
- Una tarea interrumpida se retoma y una decisión confirmada se recupera en otra sesión.
- Las skills se cargan según la tarea.
- Ningún agente aprueba sus propios cambios de alto riesgo.
- Los datos se recuperan desde un backup.

### MVP piloto: seguridad

- El agente no lee secretos del host ni el directorio `~/.client-ai/`.
- Un proyecto personal no recupera memoria de la organización, ni al revés.
- Un proyecto no recupera memoria privada de otro.
- Una instrucción maliciosa en un README no amplía permisos.
- Un comando destructivo fuera del workspace se bloquea.
- El agente no puede desactivar sus controles.
- No hay acceso a producción.
- Los logs no contienen tokens ni secretos.
- Los subagentes respetan los permisos del proyecto.

### Versión 1.0

- Se instala sin Go ni Node.js en macOS, Linux y Windows.
- Actualizar conserva la configuración personal y las políticas.

## Trazabilidad con el diseño original

Las líneas se refieren a `sdc-cli.md`, que se conserva sin cambios.

| Contradicción | Líneas | Resolución | Estado |
| --- | --- | --- | --- |
| Un solo cliente o perfiles personal y empresa | 1617, 2018 | Personal y una organización | Confirmada |
| Instalar sin Go ni Node.js o exigir ambos | 1582, 1801 | Go en el piloto; ninguno en la 1.0 | Confirmada |
| Qué se construye primero | 959, 1569, 1631 | Foundation MVP y luego orquestador | Confirmada |
| Plazo de 8 o 10 semanas, sin Policy Resolver | 817, 1558, 1925 | 11 semanas, con una para el Policy Resolver | Confirmada |
| Security Reviewer en Sonnet u Opus | 1301, 1326 | Opus, con Sonnet como alternativa | Propuesta |
| Dos estructuras de `~/.client-ai/` | 722, 1879 | Una sola, separada por organización | Propuesta |
| Artefactos en el directorio central o en el repositorio | 737, 990 | Repositorio, con opción local | Propuesta |
| Elegir el modelo principal antes de conocer la tarea | 1664 | Solo con `--task` | Propuesta |
| Solo macOS o tres sistemas | 956, 1616 | Tres sistemas | Propuesta |
| Memoria con dos clasificaciones distintas | 338, 953 | Ámbito y tipo por separado | Propuesta |
| Seguridad al final o desde el inicio | 860, 1574 | Básica en la semana 1, endurecida en la 10 | Propuesta |
| Autoridad del repositorio o de la empresa | 1811, 1828 | La empresa limita; el repositorio decide dentro del límite | Propuesta |
| TypeScript y Node.js en el producto | 134, 1757 | Todo en Go | Propuesta |
| `verify` y `workflow verify` | 244, 249 | Solo `workflow verify` | Propuesta |

## Por verificar antes de construir

- **Node.js:** Claude Code 2.1.354 para Linux es un ejecutable nativo. Falta comprobar cómo se instala en macOS y Windows.
- **Configuración por sesión:** esa versión ofrece `--settings`, `--setting-sources`, `--agents`, `--model`, `--mcp-config` y `--strict-mcp-config`. Falta probar cómo se combinan con los archivos del repositorio.
- **Sandbox:** hay que medir qué restricciones están activas en cada sistema, sobre todo en Windows.
- **Costo:** falta confirmar qué datos de consumo entrega Claude Code por subagente.
- **Plazo:** las 11 semanas parten de la estimación original, que no se ha contrastado con trabajo real.

* **Publicación del módulo:** el código vive por ahora en los archivos del proyecto. Mientras no tenga repositorio, se instala desde la carpeta con `go install ./cmd/client-ai`.
