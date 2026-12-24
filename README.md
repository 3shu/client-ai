# client-ai

CLI local en Go que prepara, limita y registra sesiones de [Claude Code](https://claude.com/claude-code) sobre varios repositorios. No reemplaza a Claude Code ni es otro agente.

Al ejecutar `client-ai start` dentro de un repositorio, la herramienta:

1. identifica a qué ámbito pertenece (personal o una organización);
2. calcula la política efectiva;
3. abre la instancia de Claude Code de ese ámbito con esa configuración;
4. al cerrar, guarda un resumen para la sesión siguiente.

## Estado

En desarrollo, todavía sin versión publicada. Las semanas 1 a 8 están cerradas y quedan pendientes la interfaz propia, skills y revisión, seguridad, e integración y piloto.

## Principios

- **Ámbitos aislados.** Cada ámbito usa su propia instancia de Claude Code. Si falla, la sesión no se abre; nunca se usa otra. Los datos, memorias y credenciales no pasan de un ámbito a otro.
- **Denegar por defecto.** Solo se permite lo que dice la política, y en las restricciones gana la más estricta.
- **Sin efectos en tu configuración.** `client-ai` no modifica `~/.claude` ni el directorio de ninguna instancia.
- **Sin `bypassPermissions`.**

## Requisitos

- Go 1.25 o posterior, para instalarlo.
- Git.
- Claude Code 2.1.354 o posterior, con sesión iniciada en cada instancia.
- Para el sandbox de Claude Code:

| Sistema | Sandbox |
| --- | --- |
| macOS | No requiere instalar nada |
| Linux y WSL2 | Requiere `bwrap` y `socat` |
| Windows nativo | No existe; cada comando pide aprobación |

## Instalación

Desde una copia del repositorio:

```bash
go install ./cmd/client-ai
```

El binario queda en `$(go env GOPATH)/bin`, que debe estar en tu `PATH`.

## Primeros pasos

Los ejemplos usan una organización ficticia, `acme`.

```bash
# 1. Crea ~/.client-ai y registra las instancias de Claude Code
client-ai init --org acme \
  --org-remote 'github.com/acme/*' \
  --work-config-dir /Users/me/.claude-work

# 2. Comprueba el sistema, la configuración y cada instancia
client-ai doctor

# 3. Registra repositorios; el ámbito siempre es explícito
client-ai project add ~/src/my-app --personal
client-ai project add ~/work/api --org acme

# 4. Abre una sesión
cd ~/src/my-app
client-ai start
```

También basta con ejecutar `client-ai`, sin argumentos, dentro de un repositorio: pregunta lo que falte por configurar o registrar y abre su propio shell, con Claude Code por debajo. Si la entrada o la salida no es una terminal, muestra la ayuda.

Sin organización basta con `client-ai init`.

`--work-config-dir` es el `CLAUDE_CONFIG_DIR` de la instancia de trabajo; `claude auth status` lo muestra como `configDirectory`. Si abres esa instancia con un alias de la shell, `client-ai` no puede verlo: indica la ruta absoluta.

`init` nunca sobrescribe. Si `config.yaml` ya existe y añades una organización, asígnale la instancia a mano; `init` avisa de lo que falta.

## Comandos

| Comando | Qué hace |
| --- | --- |
| (ninguno) | Abre el shell; antes pregunta lo que falte por configurar |
| `init` | Crea `~/.client-ai` y registra las instancias |
| `doctor` | Comprueba el sistema, la configuración y las instancias. Solo lee |
| `project add <ruta> (--org <id> \| --personal)` | Registra un repositorio |
| `project list`, `project info <id>` | Consulta los proyectos |
| `config validate` | Revisa todos los archivos y muestra todos los problemas |
| `config show [proyecto]` | Muestra la política efectiva y el origen de cada valor |
| `start` | Abre Claude Code con la política del repositorio |
| `memory add`, `search`, `consolidate`, `remove` | Gestiona la memoria del proyecto |
| `workflow list`, `verify`, `drop` | Gestiona las tareas del proyecto |

`client-ai <comando> --help` muestra las opciones de cada uno.

## Tareas

```bash
client-ai start --task "Migrar la tabla de sesiones"   # crea una tarea
client-ai workflow list                                # tareas abiertas
client-ai start --resume 3                             # retoma la tarea 3
client-ai workflow verify 3                            # prueba y ofrece cerrarla
```

- El riesgo de la tarea elige el modelo, salvo que uses `--model`, y limita los subagentes.
- El texto de la tarea no debe contener secretos: otros procesos de la computadora pueden verlo mientras dura la sesión.
- Una tarea se cierra solo con evidencia vigente, que obtiene una persona. `verify` ejecuta `project.test_command` sin shell y **fuera del sandbox, con tus permisos**. Si el proyecto no lo define, pide qué comprobaste.
- El documento de cada tarea se guarda en `.client-ai/work/`, dentro del repositorio. La primera vez se pregunta si se versiona con Git.

## Memoria

Claude propone reglas, decisiones y notas de arquitectura, y una persona las aprueba con `client-ai memory consolidate`. Solo lo aprobado llega a las sesiones siguientes del mismo proyecto. La memoria automática de Claude Code se desactiva en estas sesiones.

## Configuración

Todo vive en `~/.client-ai/`:

```
config.yaml              instancias de Claude Code y ámbito de cada una
profiles/<id>.yaml       preferencias y política por ámbito
organizations/<id>/      política, seguridad, modelos y flujos de la organización
projects/<id>.yaml       proyectos registrados (fuente de verdad)
data/client-ai.db        SQLite: copia de proyectos, sesiones, memoria, tareas y auditoría
```

La política efectiva combina producto, perfil, organización, repositorio y tarea. El esquema, las reglas de fusión y los códigos de error están en [`docs/politicas.md`](docs/politicas.md).

## Limitaciones actuales

- No se carga ningún servidor MCP, aunque la política lo permita.
- El shell y `start` necesitan una terminal interactiva.
- La búsqueda en la memoria compara palabras, no significados.

## Desarrollo

```bash
gofmt -l .
go vet ./...
go test ./...
```

Las pruebas usan un HOME temporal y un ejecutable falso de Claude: no tocan tu configuración real. La CI ejecuta las pruebas en macOS (Intel), Linux y Windows, y compila para `amd64` y `arm64`.

```
cmd/client-ai/   arranque
internal/        un paquete por módulo
docs/            especificación, políticas y planes por semana
```

Las diferencias entre sistemas quedan en `internal/platform`.

## Documentación

- [Especificación](docs/especificacion.md)
- [Políticas y configuración por capas](docs/politicas.md)
- [Contexto y decisiones del proyecto](context.md)
